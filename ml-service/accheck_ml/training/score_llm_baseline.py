"""
Chấm LLM baseline (dự đoán nhãn xung đột trực tiếp từ câu yêu cầu + ma trận phân quyền) theo cùng các nhóm mẫu như
evaluate_dataset, và so từng mẫu với hệ Hybrid-ACCheck (kiểm định McNemar).

    python -m accheck_ml.training.score_llm_baseline \
        --preds .cache/kaggle/llmout/llm_preds_zeroshot.jsonl \
        --system-eval test=.cache/eval15_test_v5.txt test_core=.cache/eval15_test_core_v5.txt

Notebook sinh dự đoán: colab/llm_baseline_kaggle.ipynb (Qwen2.5-7B-Instruct trên GPU Kaggle).
Đáp án LLM không đọc được → tính là sai (nhãn "?").
"""
from __future__ import annotations

import argparse
import json
import math
import re
from pathlib import Path

from accheck_ml.training.evaluate_dataset import _scores, bootstrap_ci


def mcnemar(sys_ok: list[bool], llm_ok: list[bool]) -> tuple[int, int, float]:
    """b = hệ đúng / LLM sai, c = hệ sai / LLM đúng; p-value 2 phía (xấp xỉ chi-bình phương có hiệu chỉnh liên tục)."""
    b = sum(s and not m for s, m in zip(sys_ok, llm_ok))
    c = sum(m and not s for s, m in zip(sys_ok, llm_ok))
    if b + c == 0:
        return b, c, 1.0
    chi2 = (abs(b - c) - 1) ** 2 / (b + c)
    return b, c, math.erfc(math.sqrt(chi2 / 2))


def system_wrong_ids(path: str) -> set[str]:
    return set(re.findall(r"^\[([A-Za-z0-9_]+)\] expected=", Path(path).read_text(encoding="utf-8"), re.M))


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--dataset", default="data/processed/hybrid_accheck_dataset_merged.json")
    ap.add_argument("--preds", required=True)
    ap.add_argument("--system-eval", nargs="*", default=[], metavar="SPLIT=FILE",
                    help="file output evaluate_dataset của hệ trên split đó (lấy danh sách case sai)")
    args = ap.parse_args()

    data = {r["id"]: r for r in json.loads(Path(args.dataset).read_text(encoding="utf-8"))}
    preds = [json.loads(line) for line in Path(args.preds).read_text(encoding="utf-8").splitlines() if line.strip()]
    rows = [(data[p["id"]], p["pred"] or "?") for p in preds if p["id"] in data]
    wrong = {k: system_wrong_ids(v) for k, v in (a.split("=", 1) for a in args.system_eval)}
    print(f"{args.preds}: {len(rows)} mẫu, không đọc được đáp án: {sum(p['pred'] is None for p in preds)}")

    groups = [
        ("test_core (200 gốc)", lambda r: r["split"] == "test_core"),
        ("test (tất cả)", lambda r: r["split"] == "test"),
        ("test / requirement", lambda r: r["split"] == "test" and r.get("kind") == "requirement"),
        ("test / story", lambda r: r["split"] == "test" and r.get("kind") == "story"),
        ("test / Sakuna source-verdict", lambda r: r["split"] == "test" and r.get("label_method") == "source-verdict"),
        ("test / gold-projected", lambda r: r["split"] == "test" and r.get("bio_quality") == "gold-projected"),
        ("test / silver", lambda r: r["split"] == "test" and r.get("label_method") == "perturbation"
         and r.get("bio_quality") != "gold-projected"),
    ]
    for name, keep in groups:
        sub = [(r, p) for r, p in rows if keep(r)]
        if not sub:
            continue
        pairs = [(r["conflict_label"], p) for r, p in sub]
        acc, mf1, f1 = _scores(pairs)
        (alo, ahi), (flo, fhi) = bootstrap_ci(pairs)
        line = (f"{name:30} n={len(sub):<5} accuracy={acc * 100:5.1f}% [{alo * 100:.1f}–{ahi * 100:.1f}]  "
                f"macro-F1={mf1:.3f} [{flo:.3f}–{fhi:.3f}]  " + " ".join(f"{k.split()[0]}={v:.2f}" for k, v in f1.items()))
        split = sub[0][0]["split"]
        if split in wrong:
            sys_ok = [r["id"] not in wrong[split] for r, _ in sub]
            llm_ok = [r["conflict_label"] == p for r, p in sub]
            b, c, pv = mcnemar(sys_ok, llm_ok)
            line += (f"\n{'':30} hệ Hybrid-ACCheck: {sum(sys_ok) / len(sub) * 100:5.1f}%  | McNemar: hệ đúng/LLM sai={b}, "
                     f"hệ sai/LLM đúng={c}, p={pv:.2g}")
        print(line)


if __name__ == "__main__":
    main()
