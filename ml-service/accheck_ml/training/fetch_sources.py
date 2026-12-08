"""
Tải toàn bộ nguồn dữ liệu ngoài theo danh mục data/sources.json (Zenodo, Hugging Face, GitHub).

  - Mỗi nguồn vào data/raw/external/<slug>/, giữ nguyên file gốc, kèm _source.json:
    tiêu đề, tác giả, giấy phép, đường dẫn gốc, danh sách file (cỡ, sha256), thời điểm tải.
  - Nguồn đã tải đủ thì bỏ qua (dùng --force để tải lại).
  - Bỏ qua và ghi lý do: nguồn bị khóa (restricted / gated), file lớn hơn --max-mb.
  - Báo cáo tổng hợp: data/raw/external/_fetch_report.json

Chỉ tải về, KHÔNG xử lý (giải nén, lọc, làm sạch là bước sau).

Chạy (từ thư mục ml-service):
  python -m accheck_ml.training.fetch_sources                  # tất cả
  python -m accheck_ml.training.fetch_sources --only pure hf-neodataset
"""
from __future__ import annotations

import argparse
import hashlib
import json
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

UA = {"User-Agent": "accheck-ml-fetch/1.0"}


def get_json(url: str):
    req = urllib.request.Request(url, headers={**UA, "Accept": "application/json"})
    with urllib.request.urlopen(req, timeout=60) as r:
        return json.load(r)


def download(url: str, dest: Path, max_bytes: int) -> dict:
    """Tải 1 file (thử lại 3 lần); trả {file, bytes, sha256} hoặc {file, skipped}."""
    last = None
    for attempt in range(3):
        try:
            req = urllib.request.Request(url, headers=UA)
            with urllib.request.urlopen(req, timeout=120) as r:
                length = int(r.headers.get("Content-Length") or 0)
                if length and length > max_bytes:
                    return {"file": dest.name, "skipped": f"lớn hơn giới hạn ({length / 1e6:.1f} MB)"}
                h, size = hashlib.sha256(), 0
                dest.parent.mkdir(parents=True, exist_ok=True)
                tmp = dest.with_suffix(dest.suffix + ".part")
                with open(tmp, "wb") as f:
                    while chunk := r.read(1 << 20):
                        size += len(chunk)
                        if size > max_bytes:
                            f.close()
                            tmp.unlink(missing_ok=True)
                            return {"file": dest.name, "skipped": f"lớn hơn giới hạn (> {max_bytes / 1e6:.0f} MB)"}
                        h.update(chunk)
                        f.write(chunk)
                tmp.replace(dest)
                return {"file": dest.name, "bytes": size, "sha256": h.hexdigest()}
        except (urllib.error.URLError, TimeoutError, ConnectionError) as e:
            last = e
            time.sleep(2 * (attempt + 1))
    return {"file": dest.name, "error": str(last)}


# ---------- Từng loại nguồn ----------

def fetch_zenodo(src: dict, out: Path, max_bytes: int) -> dict:
    rec = get_json(f"https://zenodo.org/api/records/{src['id']}")
    m = rec["metadata"]
    meta = {
        "title": m.get("title"),
        "creators": [c.get("name") for c in m.get("creators", [])],
        "license": (m.get("license") or {}).get("id"),
        "doi": rec.get("doi"),
        "url": f"https://zenodo.org/records/{src['id']}",
        "access_right": m.get("access_right"),
    }
    if m.get("access_right") != "open":
        return {**meta, "status": "bỏ qua: không mở công khai", "files": []}
    files = []
    for f in rec.get("files", []):
        if f.get("size", 0) > max_bytes:
            files.append({"file": f["key"], "skipped": f"lớn hơn giới hạn ({f['size'] / 1e6:.1f} MB)"})
            continue
        files.append(download(f["links"]["self"], out / f["key"], max_bytes))
    return {**meta, "files": files}


def fetch_huggingface(src: dict, out: Path, max_bytes: int) -> dict:
    info = get_json(f"https://huggingface.co/api/datasets/{src['id']}")
    lic = [t.split(":", 1)[1] for t in info.get("tags", []) if t.startswith("license:")]
    meta = {
        "title": src["id"],
        "creators": [info.get("author")],
        "license": lic[0] if lic else (info.get("cardData") or {}).get("license"),
        "url": f"https://huggingface.co/datasets/{src['id']}",
    }
    if info.get("gated"):
        return {**meta, "status": f"bỏ qua: gated ({info.get('gated')}), cần xin quyền", "files": []}
    tree = get_json(f"https://huggingface.co/api/datasets/{src['id']}/tree/main?recursive=true")
    files = []
    for f in tree:
        if f.get("type") != "file" or f["path"] == ".gitattributes":
            continue
        if f.get("size", 0) > max_bytes:
            files.append({"file": f["path"], "skipped": f"lớn hơn giới hạn ({f['size'] / 1e6:.1f} MB)"})
            continue
        url = f"https://huggingface.co/datasets/{src['id']}/resolve/main/{urllib.parse.quote(f['path'])}"
        files.append(download(url, out / f["path"], max_bytes))
    return {**meta, "files": files}


def fetch_github(src: dict, out: Path, max_bytes: int) -> dict:
    owner_repo = src["id"]
    meta = {"title": owner_repo, "creators": [owner_repo.split("/")[0]], "license": src.get("license"),
            "url": f"https://github.com/{owner_repo}"}
    if not src.get("paths"):
        res = download(f"https://codeload.github.com/{owner_repo}/zip/HEAD", out / "repo.zip", max_bytes)
        return {**meta, "files": [res]}
    # Repo quá lớn: chỉ tải các file nằm dưới những thư mục con khai báo trong "paths".
    tree = get_json(f"https://api.github.com/repos/{owner_repo}/git/trees/HEAD?recursive=1")["tree"]
    files = []
    for t in tree:
        if t["type"] != "blob" or not any(t["path"].startswith(p) for p in src["paths"]):
            continue
        url = f"https://raw.githubusercontent.com/{owner_repo}/HEAD/{urllib.parse.quote(t['path'])}"
        files.append(download(url, out / t["path"], max_bytes))
    return {**meta, "files": files}


FETCHERS = {"zenodo": fetch_zenodo, "huggingface": fetch_huggingface, "github": fetch_github}


def main() -> None:
    parser = argparse.ArgumentParser(description="Tải nguồn dữ liệu ngoài theo data/sources.json")
    parser.add_argument("--manifest", default="data/sources.json")
    parser.add_argument("--out-dir", default="data/raw/external")
    parser.add_argument("--max-mb", type=float, default=80)
    parser.add_argument("--only", nargs="*", help="chỉ tải các slug này")
    parser.add_argument("--force", action="store_true")
    args = parser.parse_args()

    sources = json.loads(Path(args.manifest).read_text(encoding="utf-8"))["sources"]
    if args.only:
        sources = [s for s in sources if s["slug"] in args.only]
    root, max_bytes = Path(args.out_dir), int(args.max_mb * 1e6)
    report = []
    for i, src in enumerate(sources, 1):
        out = root / src["slug"]
        marker = out / "_source.json"
        if marker.exists() and not args.force:
            prev = json.loads(marker.read_text(encoding="utf-8"))
            report.append({"slug": src["slug"], **{k: prev.get(k) for k in ("license", "status")}, "cached": True,
                           "files": prev.get("files", [])})
            print(f"[{i}/{len(sources)}] {src['slug']}: đã có, bỏ qua")
            continue
        try:
            result = FETCHERS[src["type"]](src, out, max_bytes)
        except Exception as e:  # noqa: BLE001 — ghi lỗi của nguồn này rồi đi tiếp
            result = {"status": f"lỗi: {e}", "files": []}
        ok = [f for f in result["files"] if "bytes" in f]
        result.setdefault("status", "ok" if ok else ("không có file tải được" if result["files"] else "không có file"))
        entry = {**src, **result, "fetched_at": datetime.now(timezone.utc).isoformat(timespec="seconds")}
        out.mkdir(parents=True, exist_ok=True)
        marker.write_text(json.dumps(entry, ensure_ascii=False, indent=1), encoding="utf-8")
        report.append({"slug": src["slug"], "license": result.get("license"), "status": result["status"],
                       "files": result["files"]})
        size = sum(f.get("bytes", 0) for f in result["files"])
        skipped = [f for f in result["files"] if "skipped" in f or "error" in f]
        print(f"[{i}/{len(sources)}] {src['slug']}: {result['status']} · {len(ok)} file · {size / 1e6:.1f} MB"
              + (f" · bỏ qua {len(skipped)}" if skipped else ""))

    # Báo cáo tổng luôn dựng lại từ _source.json của MỌI nguồn (kể cả khi chạy --only).
    root.mkdir(parents=True, exist_ok=True)
    report = []
    for marker in sorted(root.glob("*/_source.json")):
        e = json.loads(marker.read_text(encoding="utf-8"))
        report.append({"slug": e["slug"], "license": e.get("license"), "status": e.get("status"),
                       "files": e.get("files", [])})
    (root / "_fetch_report.json").write_text(json.dumps(report, ensure_ascii=False, indent=1), encoding="utf-8")
    total = sum(f.get("bytes", 0) for r in report for f in r["files"])
    print(f"\nXong: {sum(1 for r in report if r['status'] == 'ok')}/{len(report)} nguồn tải được, {total / 1e6:.1f} MB")


if __name__ == "__main__":
    main()
