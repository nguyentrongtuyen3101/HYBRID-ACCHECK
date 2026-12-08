"""
Fine-tune DeBERTa-v3-base cho Token Classification (BIO) — bản cải thiện.

Cải thiện:
  - Chỉ dùng User Story (bỏ AC trống)
  - Class weights chống đoán toàn O
  - LR thấp, warmup, gradient clip

Chạy:
  accheck-ml-train \\
    --bio-file data/processed/bio_token_labels.json \\
    --output-dir data/models/deberta-extractor \\
    --epochs 10 --batch-size 8 --lr 1e-5
"""
from __future__ import annotations

import argparse
import json
import time
from collections import Counter
from pathlib import Path

import numpy as np
import torch
from torch import nn
from datasets import Dataset, DatasetDict
from transformers import (
    TrainerCallback,
    AutoModelForTokenClassification,
    AutoTokenizer,
    DataCollatorForTokenClassification,
    Trainer,
    TrainingArguments,
    set_seed,
)
import evaluate
import transformers

# transformers 5.x bỏ warmup_ratio (warmup_steps nhận số thực = tỉ lệ); 4.x vẫn dùng warmup_ratio
_TF5 = int(transformers.__version__.split(".")[0]) >= 5


def load_bio_records(path: str, us_only: bool = True):
    with open(path, encoding="utf-8") as f:
        data = json.load(f)
    records = data["records"]
    filtered = []
    for r in records:
        if not any(l != "O" for l in r["labels"]):
            continue
        if us_only and "_AC" in str(r.get("id", "")):
            continue
        filtered.append(r)
    print(f"Loaded {len(records)} records, kept {len(filtered)} (us_only={us_only})")
    return filtered, data["label_list"]


def build_label_maps(label_list):
    label2id = {l: i for i, l in enumerate(label_list)}
    id2label = {i: l for l, i in label2id.items()}
    return label2id, id2label


def compute_class_weights(records, label2id):
    counter = Counter()
    for r in records:
        for lab in r["labels"]:
            counter[lab] += 1
    n_labels = len(label2id)
    total = sum(counter.values()) or 1
    weights = []
    for i in range(n_labels):
        name = [k for k, v in label2id.items() if v == i][0]
        count = max(counter.get(name, 1), 1)
        w = min(total / (n_labels * count), 20.0)
        weights.append(w)
    mapping = {name: round(weights[label2id[name]], 2) for name in label2id}
    print("Class weights:", mapping)
    return torch.tensor(weights, dtype=torch.float)


def align_labels_with_tokenizer(examples, tokenizer, label2id, max_length):
    tokenized = tokenizer(
        examples["tokens"],
        is_split_into_words=True,
        truncation=True,
        max_length=max_length,
        padding=False,
    )
    all_labels = []
    for i, word_labels in enumerate(examples["labels"]):
        word_ids = tokenized.word_ids(batch_index=i)
        label_ids = []
        previous_word_idx = None
        for word_idx in word_ids:
            if word_idx is None:
                label_ids.append(-100)
            elif word_idx != previous_word_idx:
                lab = word_labels[word_idx] if word_idx < len(word_labels) else "O"
                label_ids.append(label2id.get(lab, label2id["O"]))
            else:
                lab = word_labels[word_idx] if word_idx < len(word_labels) else "O"
                if lab.startswith("B-"):
                    lab = "I-" + lab[2:]
                label_ids.append(label2id.get(lab, label2id["O"]))
            previous_word_idx = word_idx
        all_labels.append(label_ids)
    tokenized["labels"] = all_labels
    return tokenized


class ProgressCallback(TrainerCallback):
    """Ghi tiến độ ra file JSONL (mỗi dòng 1 sự kiện) để train_monitor.py hiển thị trên trình duyệt."""

    def __init__(self, path: str, meta: dict):
        self.path, self.meta = Path(path), meta
        self.path.parent.mkdir(parents=True, exist_ok=True)

    def write(self, **event) -> None:
        event["time"] = time.time()
        with open(self.path, "a", encoding="utf-8") as f:
            f.write(json.dumps(event, ensure_ascii=False, default=float) + "\n")

    def on_train_begin(self, args, state, control, **kwargs):
        self.write(event="start", max_steps=state.max_steps, epochs=args.num_train_epochs, **self.meta)

    def on_step_end(self, args, state, control, **kwargs):
        if state.global_step % 2 == 0 or state.global_step == state.max_steps:
            self.write(event="step", step=state.global_step, max_steps=state.max_steps, epoch=state.epoch)

    def on_log(self, args, state, control, logs=None, **kwargs):
        nums = {}
        for k, v in (logs or {}).items():  # transformers 5.x có thể ghi số dưới dạng chuỗi ('2.509')
            try:
                nums[k] = float(v)
            except (TypeError, ValueError):
                pass
        self.write(**{"event": "log", "step": state.global_step, "epoch": state.epoch, **nums})

    def on_train_end(self, args, state, control, **kwargs):
        self.write(event="train_end", step=state.global_step)


class WeightedTrainer(Trainer):
    def __init__(self, class_weights=None, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self.class_weights = class_weights

    def compute_loss(self, model, inputs, return_outputs=False, **kwargs):
        labels = inputs.pop("labels")
        outputs = model(**inputs)
        logits = outputs.logits
        weights = self.class_weights
        if weights is not None:
            weights = weights.to(device=logits.device, dtype=logits.dtype)
        loss_fct = nn.CrossEntropyLoss(weight=weights, ignore_index=-100)
        loss = loss_fct(logits.view(-1, model.config.num_labels), labels.view(-1))
        return (loss, outputs) if return_outputs else loss


def compute_metrics_builder(id2label, metric):
    def compute_metrics(eval_pred):
        logits, labels = eval_pred
        predictions = np.argmax(logits, axis=-1)
        true_predictions, true_labels = [], []
        for pred, lab in zip(predictions, labels):
            pred_seq, lab_seq = [], []
            for p, l in zip(pred, lab):
                if l == -100:
                    continue
                pred_seq.append(id2label[int(p)])
                lab_seq.append(id2label[int(l)])
            true_predictions.append(pred_seq)
            true_labels.append(lab_seq)
        results = metric.compute(predictions=true_predictions, references=true_labels)
        return {
            "precision": results.get("overall_precision", 0.0) or 0.0,
            "recall": results.get("overall_recall", 0.0) or 0.0,
            "f1": results.get("overall_f1", 0.0) or 0.0,
            "accuracy": results.get("overall_accuracy", 0.0) or 0.0,
        }
    return compute_metrics


def evaluate_rows(trainer, tokenizer, rows, label2id, id2label, max_length) -> dict:
    """Chấm trên tập test theo từng nhóm: toàn bộ test, phần nhãn gốc của tác giả (gold-projected),
    phần nhãn luật (silver), câu story / requirement, và test_core (200 mẫu gốc)."""
    from seqeval.metrics import classification_report

    ds = Dataset.from_list([{"tokens": r["tokens"], "labels": r["labels"], "id": r["id"]} for r in rows])
    tok = ds.map(lambda ex: align_labels_with_tokenizer(ex, tokenizer, label2id, max_length), batched=True,
                 remove_columns=["tokens", "id"])
    pred = trainer.predict(tok)
    preds = np.argmax(pred.predictions, axis=-1)
    seqs = []
    for p_row, l_row in zip(preds, pred.label_ids):
        ps, ls = [], []
        for p, l in zip(p_row, l_row):
            if l != -100:
                ps.append(id2label[int(p)])
                ls.append(id2label[int(l)])
        seqs.append((ps, ls))

    def score(idx):
        if not idx:
            return None
        rep = classification_report([seqs[i][1] for i in idx], [seqs[i][0] for i in idx], output_dict=True,
                                    zero_division=0)
        return {k: {"f1": round(v["f1-score"], 3), "support": int(v["support"])} for k, v in rep.items()
                if k not in ("macro avg", "weighted avg")}

    groups = {
        "test (tất cả)": [i for i, r in enumerate(rows) if r.get("split") == "test"],
        "test — nhãn gốc tác giả": [i for i, r in enumerate(rows) if r.get("split") == "test" and r.get("quality") == "gold-projected"],
        "test — nhãn luật": [i for i, r in enumerate(rows) if r.get("split") == "test" and r.get("quality") == "silver"],
        "test — story": [i for i, r in enumerate(rows) if r.get("split") == "test" and r.get("kind") == "story"],
        "test — requirement": [i for i, r in enumerate(rows) if r.get("split") == "test" and r.get("kind") == "requirement"],
        "test_core (200 gốc)": [i for i, r in enumerate(rows) if r.get("split") == "test_core"],
    }
    return {g: score(idx) for g, idx in groups.items()}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--bio-file", default="data/processed/bio_token_labels.json")
    parser.add_argument("--output-dir", default="data/models/deberta-extractor")
    parser.add_argument("--model", default="microsoft/deberta-v3-base")
    parser.add_argument("--epochs", type=int, default=10)
    parser.add_argument("--batch-size", type=int, default=8)
    parser.add_argument("--lr", type=float, default=1e-5)
    parser.add_argument("--max-length", type=int, default=128)
    parser.add_argument("--seed", type=int, default=42)
    parser.add_argument("--cpu", action="store_true")
    parser.add_argument("--include-ac", action="store_true")
    parser.add_argument("--train-fraction", type=float, default=1.0,
                        help="chỉ dùng 1 phần tập train (vd. 0.25) để vẽ đường học: thêm dữ liệu còn giúp không")
    parser.add_argument("--no-save", action="store_true", help="không lưu checkpoint/model (chạy thử đường học)")
    parser.add_argument("--warmup-ratio", type=float, default=0.1)
    parser.add_argument("--progress-file", help="ghi tiến độ JSONL cho train_monitor.py")
    parser.add_argument("--train-licenses", nargs="*", default=None,
                        help="chỉ train trên bản ghi có license_use thuộc danh sách (vd. train); mặc định lấy hết")
    parser.add_argument("--oversample", nargs="*", default=[], metavar="QUALITY=N",
                        help="nhân bản bản ghi train theo chất lượng nhãn, vd. gold-projected=3 (câu nhãn tác giả "
                             "ít nhưng sát thực tế hơn silver)")
    args = parser.parse_args()

    set_seed(args.seed)
    records, label_list = load_bio_records(args.bio_file, us_only=not args.include_ac)
    label2id, id2label = build_label_maps(label_list)

    def to_ds(rows):
        return Dataset.from_list([{"tokens": r["tokens"], "labels": r["labels"], "id": r["id"]} for r in rows])

    if any("split" in r for r in records):
        # Bộ gộp (bio_token_labels_merged.json) đã chia sẵn theo câu: train / val / test / test_core.
        # test và test_core không bao giờ dùng để train hay chọn checkpoint.
        train_rows = [r for r in records if r.get("split") == "train"
                      and (args.train_licenses is None or r.get("license_use", "train") in args.train_licenses)]
        if args.train_fraction < 1.0:
            import random
            rng = random.Random(args.seed)
            train_rows = rng.sample(train_rows, int(len(train_rows) * args.train_fraction))
        for spec in args.oversample:
            q, n = spec.split("=")
            extra = [r for r in train_rows if r.get("quality") == q]
            train_rows = train_rows + extra * (int(n) - 1)
            print(f"Oversample {q}: {len(extra)} bản ghi × {n}")
        val_rows = [r for r in records if r.get("split") == "val"]
        test_rows = [r for r in records if r.get("split") in ("test", "test_core")]
        class_weights = compute_class_weights(train_rows, label2id)
        raw_datasets = DatasetDict({"train": to_ds(train_rows), "validation": to_ds(val_rows)})
    else:
        test_rows = []
        class_weights = compute_class_weights(records, label2id)
        split = to_ds(records).train_test_split(test_size=0.15, seed=args.seed)
        raw_datasets = DatasetDict({"train": split["train"], "validation": split["test"]})
    print(f"Train: {len(raw_datasets['train'])}, Val: {len(raw_datasets['validation'])}")

    tokenizer = AutoTokenizer.from_pretrained(args.model)
    model = AutoModelForTokenClassification.from_pretrained(
        args.model,
        num_labels=len(label_list),
        id2label=id2label,
        label2id=label2id,
    )
    # transformers 5.x nạp theo dtype của checkpoint (có thể là FP16); mixed precision
    # cần trọng số FP32, nếu không GradScaler báo "Attempting to unscale FP16 gradients".
    model = model.float()

    def tokenize_fn(examples):
        return align_labels_with_tokenizer(examples, tokenizer, label2id, args.max_length)

    tokenized = raw_datasets.map(tokenize_fn, batched=True, remove_columns=["tokens", "id"])
    data_collator = DataCollatorForTokenClassification(tokenizer=tokenizer)
    metric = evaluate.load("seqeval")

    training_args = TrainingArguments(
        output_dir=args.output_dir,
        learning_rate=args.lr,
        per_device_train_batch_size=args.batch_size,
        per_device_eval_batch_size=args.batch_size,
        num_train_epochs=args.epochs,
        weight_decay=0.01,
        eval_strategy="epoch",
        save_strategy="no" if args.no_save else "epoch",
        load_best_model_at_end=not args.no_save,
        **({"warmup_steps": args.warmup_ratio} if _TF5 else {"warmup_ratio": args.warmup_ratio}),
        fp16=torch.cuda.is_available() and not args.cpu,  # GPU (vd. Colab): nửa độ chính xác, nhanh gấp ~2
        max_grad_norm=1.0,
        metric_for_best_model="f1",
        greater_is_better=True,
        logging_steps=5,
        save_total_limit=2,
        report_to="none",
        use_cpu=args.cpu,
        seed=args.seed,
    )

    trainer = WeightedTrainer(
        class_weights=class_weights,
        model=model,
        args=training_args,
        train_dataset=tokenized["train"],
        eval_dataset=tokenized["validation"],
        processing_class=tokenizer,
        data_collator=data_collator,
        compute_metrics=compute_metrics_builder(id2label, metric),
    )
    progress = None
    if args.progress_file:
        progress = ProgressCallback(args.progress_file, {
            "model": args.model, "fraction": args.train_fraction, "train_size": len(raw_datasets["train"]),
            "val_size": len(raw_datasets["validation"]), "lr": args.lr, "batch_size": args.batch_size})
        trainer.add_callback(progress)

    print("\n=== Bắt đầu train (weighted CE) ===")
    trainer.train()
    print("\n=== Validation ===")
    metrics = trainer.evaluate()
    print(metrics)

    out = Path(args.output_dir)
    out.mkdir(parents=True, exist_ok=True)
    report = {"train_size": len(raw_datasets["train"]), "val": metrics}
    if test_rows:
        if progress:
            progress.write(event="testing")
        report["test"] = evaluate_rows(trainer, tokenizer, test_rows, label2id, id2label, args.max_length)
        print(json.dumps(report["test"], ensure_ascii=False, indent=1))
    if progress:
        progress.write(event="done", report=report)
    with open(out / f"metrics_frac{args.train_fraction:g}.json", "w", encoding="utf-8") as f:
        json.dump(report, f, ensure_ascii=False, indent=1)
    if args.no_save:
        return
    trainer.save_model(str(out))
    tokenizer.save_pretrained(str(out))
    with open(out / "label_maps.json", "w", encoding="utf-8") as f:
        json.dump(
            {"label2id": label2id, "id2label": {str(k): v for k, v in id2label.items()}},
            f,
            indent=2,
        )
    print(f"\nĐã lưu model → {out}")


if __name__ == "__main__":
    main()