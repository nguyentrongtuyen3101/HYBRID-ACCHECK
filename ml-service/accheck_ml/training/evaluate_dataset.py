"""
Script đánh giá Hybrid-ACCheck trên dataset đã gán nhãn (data/processed/*.json).

Chạy: accheck-ml-eval [--dataset data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json]

In ra:
  - Confusion matrix (dự đoán vs nhãn thật) theo 6 lớp (Normal + 5 loại Conflict)
  - Precision / Recall / F1 cho từng lớp
  - Macro-F1 tổng thể (chỉ số chính dùng để so sánh baseline trong báo cáo)

LƯU Ý: Script này gọi model SBERT thật (qua HybridACCheckPipeline mặc định).
Cần đã `pip install -r requirements.txt` và có mạng để tải model lần đầu.
"""
import argparse
import asyncio
import json
from collections import defaultdict

from accheck_ml.domain.enums.conflict import EffectType
from accheck_ml.domain.schemas.access_control import PermissionMatrixRowSchema, PipelineInput
from accheck_ml.services.pipeline import HybridACCheckPipeline

ALL_LABELS = [
    "Normal",
    "Missing Permission",
    "Action Conflict",
    "Effect Conflict",
    "Scope Conflict",
    "Condition Conflict",
]


def load_dataset(path: str) -> list[dict]:
    with open(path, encoding="utf-8") as f:
        return json.load(f)


def to_payload(item: dict) -> PipelineInput:
    pm_rows = [
        PermissionMatrixRowSchema(
            role=r["role"],
            action=r["action"],
            resource=r["resource"],
            effect=EffectType(r["effect"]),
            condition=r.get("condition"),
            scope=r.get("scope"),
        )
        for r in item["permission_matrix"]
    ]
    return PipelineInput(
        user_story=item["user_story"],
        acceptance_criteria=item.get("acceptance_criteria", []),
        permission_matrix=pm_rows,
    )


def compute_prf1(confusion: dict, label: str) -> tuple[float, float, float]:
    tp = confusion[label][label]
    fp = sum(confusion[other][label] for other in ALL_LABELS if other != label)
    fn = sum(confusion[label][other] for other in ALL_LABELS if other != label)

    precision = tp / (tp + fp) if (tp + fp) > 0 else 0.0
    recall = tp / (tp + fn) if (tp + fn) > 0 else 0.0
    f1 = (2 * precision * recall / (precision + recall)) if (precision + recall) > 0 else 0.0
    return precision, recall, f1


def _scores(pairs: list[tuple[str, str]]) -> tuple[float, float, dict]:
    conf: dict = defaultdict(lambda: defaultdict(int))
    for exp, pred in pairs:
        conf[exp][pred] += 1
    f1 = {lbl: compute_prf1(conf, lbl)[2] for lbl in ALL_LABELS if sum(conf[lbl].values())}
    acc = sum(conf[lbl][lbl] for lbl in ALL_LABELS) / len(pairs)
    return acc, (sum(f1.values()) / len(f1) if f1 else 0.0), f1


def bootstrap_ci(pairs: list[tuple[str, str]], n: int = 1000, seed: int = 0) -> tuple[tuple, tuple]:
    """Khoảng tin cậy 95% (bootstrap theo mẫu) cho accuracy và Macro-F1."""
    import random
    rng = random.Random(seed)
    accs, f1s = [], []
    for _ in range(n):
        sample = [pairs[rng.randrange(len(pairs))] for _ in pairs]
        a, m, _ = _scores(sample)
        accs.append(a)
        f1s.append(m)
    accs.sort()
    f1s.sort()
    lo, hi = int(0.025 * n), int(0.975 * n) - 1
    return (accs[lo], accs[hi]), (f1s[lo], f1s[hi])


async def evaluate(dataset_path: str, splits: list[str] | None = None, per_label: int | None = None,
                   seed: int = 0) -> None:
    dataset = load_dataset(dataset_path)
    if splits:
        dataset = [x for x in dataset if x.get("split") in splits]
    if per_label:
        # lấy mẫu phân tầng: tối đa per_label mẫu mỗi nhãn (bộ gộp lớn, chạy hết mất nhiều thời gian)
        import random
        rng = random.Random(seed)
        picked = []
        for lbl in ALL_LABELS:
            rows = [x for x in dataset if x["conflict_label"] == lbl]
            rng.shuffle(rows)
            picked += rows[:per_label]
        dataset = picked
    pipeline = HybridACCheckPipeline()

    # confusion[expected][predicted] = count
    confusion: dict = defaultdict(lambda: defaultdict(int))
    by_kind: dict = defaultdict(lambda: defaultdict(lambda: defaultdict(int)))  # kind → confusion
    errors = []
    records = []  # (item, expected, predicted)

    print(f"Đang đánh giá {len(dataset)} mẫu từ {dataset_path} ...\n")

    for item in dataset:
        payload = to_payload(item)
        result = await pipeline.run(payload)
        predicted = result.conflicts[0].conflict_type.value if result.conflicts else "Normal"
        expected = item["conflict_label"]

        confusion[expected][predicted] += 1
        by_kind[item.get("kind", "story")][expected][predicted] += 1
        records.append((item, expected, predicted))
        if predicted != expected:
            errors.append((item["id"], expected, predicted, item["user_story"][:70]))

    # ---- In confusion matrix ----
    print("=== CONFUSION MATRIX (hàng = nhãn thật, cột = dự đoán) ===")
    header = " " * 22 + "".join(f"{lbl[:10]:>12}" for lbl in ALL_LABELS)
    print(header)
    for expected in ALL_LABELS:
        row = f"{expected:22}" + "".join(f"{confusion[expected][pred]:>12}" for pred in ALL_LABELS)
        print(row)

    # ---- In Precision/Recall/F1 từng lớp ----
    print("\n=== PRECISION / RECALL / F1 theo từng lớp ===")
    print(f"{'Label':22}{'Precision':>12}{'Recall':>12}{'F1':>12}{'Support':>10}")
    f1_scores = []
    for label in ALL_LABELS:
        support = sum(confusion[label].values())
        if support == 0:
            continue
        p, r, f1 = compute_prf1(confusion, label)
        f1_scores.append(f1)
        print(f"{label:22}{p:>12.3f}{r:>12.3f}{f1:>12.3f}{support:>10}")

    macro_f1 = sum(f1_scores) / len(f1_scores) if f1_scores else 0.0
    total = len(dataset)
    correct = sum(confusion[lbl][lbl] for lbl in ALL_LABELS)
    print(f"\nAccuracy tổng thể: {correct}/{total} = {correct/total*100:.1f}%")
    print(f"Macro-F1: {macro_f1:.3f}  <-- chỉ số chính dùng để so sánh baseline trong báo cáo")

    # ---- Tách theo loại câu (bộ gộp có story + requirement) ----
    if len(by_kind) > 1:
        print("\n=== THEO LOẠI CÂU ===")
        for kind, conf in sorted(by_kind.items()):
            n = sum(sum(r.values()) for r in conf.values())
            ok = sum(conf[lbl][lbl] for lbl in ALL_LABELS)
            f1s = [compute_prf1(conf, lbl)[2] for lbl in ALL_LABELS if sum(conf[lbl].values())]
            print(f"{kind:12} n={n:<5} accuracy={ok / n * 100:5.1f}%  macro-F1={sum(f1s) / len(f1s):.3f}")

    # ---- Khoảng tin cậy + tách theo cách gán nhãn ----
    pairs = [(e, p) for _, e, p in records]
    (alo, ahi), (flo, fhi) = bootstrap_ci(pairs)
    print(f"Khoảng tin cậy 95% (bootstrap 1000 lần): accuracy {alo*100:.1f}–{ahi*100:.1f}%, Macro-F1 {flo:.3f}–{fhi:.3f}")
    methods = sorted({x.get("label_method", "manual") for x, _, _ in records})
    if len(methods) > 1:
        print("\n=== THEO CÁCH GÁN NHÃN ===  (source-verdict = kết luận của tác giả Sakuna, độc lập với luật của đề tài)")
        for m in methods:
            sub = [(e, p) for x, e, p in records if x.get("label_method", "manual") == m]
            a, mf1, f1 = _scores(sub)
            (alo, ahi), (flo, fhi) = bootstrap_ci(sub)
            print(f"{m:16} n={len(sub):<5} accuracy={a*100:5.1f}% [{alo*100:.1f}–{ahi*100:.1f}]  "
                  f"macro-F1={mf1:.3f} [{flo:.3f}–{fhi:.3f}]  " + " ".join(f"{k.split()[0]}={v:.2f}" for k, v in f1.items()))
    # Perturbation: PM dựng từ nhãn BIO. Với BIO "silver" (gán bằng luật) phép đo có phần vòng tròn; với
    # "gold-projected" (nhãn gốc của tác giả nguồn chiếu lên câu) thì dòng PM đúng độc lập với luật của đề tài.
    quals = sorted({x["bio_quality"] for x, _, _ in records if x.get("label_method") == "perturbation" and x.get("bio_quality")})
    if len(quals) > 1:
        print("\n=== PERTURBATION THEO NGUỒN NHÃN BIO ===  (gold-projected = nhãn tác giả, ít vòng tròn hơn silver)")
        for q in quals:
            sub = [(e, p) for x, e, p in records if x.get("label_method") == "perturbation" and x.get("bio_quality") == q]
            a, mf1, f1 = _scores(sub)
            (alo, ahi), (flo, fhi) = bootstrap_ci(sub)
            print(f"{q:16} n={len(sub):<5} accuracy={a*100:5.1f}% [{alo*100:.1f}–{ahi*100:.1f}]  "
                  f"macro-F1={mf1:.3f} [{flo:.3f}–{fhi:.3f}]  " + " ".join(f"{k.split()[0]}={v:.2f}" for k, v in f1.items()))

    # ---- In các case sai để debug ----
    if errors:
        print(f"\n=== {len(errors)} CASE DỰ ĐOÁN SAI (để rà soát) ===")
        for id_, exp, pred, text in errors:
            print(f"[{id_}] expected={exp:20s} predicted={pred:20s} | {text}")


def main() -> None:
    parser = argparse.ArgumentParser(description="Đánh giá Hybrid-ACCheck trên dataset đã gán nhãn")
    parser.add_argument(
        "--dataset",
        default="data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json",
        help="Đường dẫn tới file dataset JSON (mặc định: data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json)",
    )
    parser.add_argument("--split", nargs="*", help="chỉ đánh giá các phần này (vd. test test_core) của bộ gộp")
    parser.add_argument("--per-label", type=int, help="lấy mẫu tối đa N mẫu mỗi nhãn")
    parser.add_argument("--seed", type=int, default=0)
    args = parser.parse_args()
    asyncio.run(evaluate(args.dataset, args.split, args.per_label, args.seed))


if __name__ == "__main__":
    main()
