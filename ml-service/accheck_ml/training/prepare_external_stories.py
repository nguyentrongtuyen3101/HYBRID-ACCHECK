"""
Bước 1 — chuẩn bị User Story từ các nguồn ngoài (data/raw/dalpiaz, data/raw/library-restaurant).

Làm gì:
  1. Đọc file thô, giữ các dòng là User Story ("As a/an …").
  2. Làm sạch chữ: chuẩn hóa Unicode, bỏ BOM, gộp khoảng trắng, đổi dấu nháy cong thành nháy thẳng.
     KHÔNG sửa chính tả (giữ câu viết thật).
  3. Loại câu trùng: trùng trong cùng nguồn, giữa các nguồn, và với dataset 200 mẫu đang có.
  4. Tách sơ bộ vai trò / hành động / tài nguyên bằng regex (dấu phẩy sau vai trò không bắt buộc, bỏ
     "be able to", cắt mệnh đề mục đích khỏi tài nguyên).
  5. Đánh dấu câu có nói về quyền (access_relevant) kèm lý do, để người rà lại trước khi gán nhãn.

Chỉ dùng thư viện chuẩn của Python.

Chạy (từ thư mục ml-service):
  python -m accheck_ml.training.prepare_external_stories \\
      --output data/interim/external_stories.json
"""
from __future__ import annotations

import argparse
import json
import re
import unicodedata
from collections import Counter
from pathlib import Path

# ---------- Nguồn dữ liệu: file → (nguồn, dự án, lĩnh vực) ----------
DALPIAZ_DOMAINS = {
    "g02-federalspending": "public-administration",
    "g03-loudoun": "public-administration",
    "g04-recycling": "public-services",
    "g05-openspending": "public-administration",
    "g08-frictionless": "research-data",
    "g10-scrumalliance": "membership-website",
    "g11-nsf": "public-administration",
    "g12-camperplus": "camp-management",
    "g13-planningpoker": "agile-tools",
    "g14-datahub": "research-data",
    "g16-mis": "library",
    "g17-cask": "data-platform",
    "g18-neurohub": "research-data",
    "g19-alfred": "elderly-care",
    "g21-badcamp": "event-management",
    "g22-rdadmp": "research-data",
    "g23-archivesspace": "archives",
    "g24-unibath": "research-data",
    "g25-duraspace": "digital-repository",
    "g26-racdam": "archives",
    "g27-culrepo": "library",
    "g28-zooniverse": "citizen-science",
}
LIBRES_DOMAINS = {
    "library-management": "library",
    "restaurant-management": "restaurant",
}

# ---------- Động từ thể hiện thao tác lên dữ liệu (dấu hiệu câu nói về quyền) ----------
PERMISSION_VERBS = {
    # xem
    "view", "see", "read", "access", "browse", "search", "find", "look", "check", "download", "export", "print",
    "display", "list", "open", "retrieve", "query", "filter",
    # sửa
    "edit", "update", "modify", "change", "manage", "maintain", "set", "configure", "customize", "customise",
    "rename", "correct", "replace", "move", "merge", "link", "tag",
    # tạo
    "create", "add", "register", "upload", "submit", "import", "deposit", "enter", "make", "post", "write",
    "record", "generate", "define", "save", "insert",
    # xóa
    "delete", "remove", "cancel", "archive", "withdraw", "discard", "purge", "deactivate",
    # duyệt, giao
    "approve", "reject", "publish", "unpublish", "assign", "share", "restrict", "grant", "revoke", "invite",
    "block", "lock", "unlock", "suspend", "moderate", "review", "verify", "validate", "accept",
    # nghiệp vụ
    "reserve", "book", "order", "pay", "borrow", "return", "renew", "comment", "rate", "transfer", "refund",
    "schedule", "track",
    # thao tác dữ liệu khác
    "hide", "mark", "select", "store", "attach", "copy", "duplicate", "flag", "close", "reopen", "sort", "annotate",
}

# Cụm động từ hai chữ: "look up", "log in"…
_PHRASAL_PARTICLES = {"up", "in", "out", "off", "on", "down", "back"}

# Cụm mở đầu không phải hành động thật: "be able to view" → "view", "automatically create" → "create"
_MODAL_PREFIX = re.compile(
    r"^(?:be\s+able\s+to|have\s+the\s+(?:ability|option|possibility)\s+to|be\s+allowed\s+to|"
    r"easily|quickly|also|always|only|automatically|manually|directly|then|still|further)\s+",
    re.IGNORECASE,
)
# "have access to X" thực chất là quyền xem X
_HAVE_ACCESS = re.compile(r"^(?:have|get|gain)\s+(?:read\s+|write\s+|full\s+)?access\s+to\s+", re.IGNORECASE)
# "edit and delete X" / "view, edit or delete X": các động từ nối tiếp ngay sau hành động chính
_MORE_VERBS = re.compile(
    r"^(?:\s*,\s*(?:and\s+|or\s+)?|\s+(?:and|or|and/or)\s+|\s*/\s*)(?P<verb>[a-z]+)\s+", re.IGNORECASE
)

_STORY = re.compile(
    r"^\W*as\s+an?\s+(?P<role>[^,]+?)\s*,?\s+i\s+"
    r"(?:(?:want|need|would\s+like|wish|would\s+love)\s+(?:to\s+)?|"
    r"(?P<neg>cannot|can\s+not|must\s+not|should\s+not(?:\s+be\s+able\s+to)?|may\s+not|am\s+not\s+allowed\s+to)\s+)"
    r"(?P<rest>.+)$",
    re.IGNORECASE,
)

# Mệnh đề mục đích / phụ: tài nguyên dừng lại trước các cụm này
_PURPOSE_BOUNDARY = re.compile(
    r"(?:,|\s+so\s+that\b|\s+so\s+i\b|\s+in\s+order\s+to\b|\s+to\s+\w+|\s+for\s+\w+|\s+via\s+\w+|\s+by\s+\w+|"
    r"\s+which\b|\s+that\s+(?:is|are|will|can)\b|\s+when\b|\s+if\b|\s+unless\b|\s+within\b|\s+from\b|\s+on\s+the\b|"
    r"\s+(?:up\s+)?until\b|\s+after\b|\s+before\b|\s+while\b|\s+as\s+long\s+as\b|\s+only\s+(?:if|when)\b|"
    r"\s+in\s+the\b|\s+with\b|\s+without\b|\s+using\b|\s+through\b|\.\s*$)",
    re.IGNORECASE,
)
_LEADING_DET = re.compile(r"^(?:the|a|an|my|our|their|his|her|its|all|any|every|some|each|new|existing)\s+", re.IGNORECASE)

_SCOPE = re.compile(r"\b(my\s+own|their\s+own|own|assigned|all|any|every)\b", re.IGNORECASE)
_NEGATION = re.compile(r"\b(cannot|can\s+not|must\s+not|should\s+not|may\s+not|not\s+be\s+able|not\s+allowed)\b", re.IGNORECASE)
_CONDITION = re.compile(r"\b(only\s+if|only\s+when|unless|provided\s+that|as\s+long\s+as)\b", re.IGNORECASE)


def clean_text(s: str) -> str:
    s = unicodedata.normalize("NFC", s).replace("﻿", "").replace(" ", " ")
    s = re.sub(r"[‘’]", "'", s)
    s = re.sub(r"[“”]", '"', s)
    return re.sub(r"\s+", " ", s).strip()


def dedup_key(s: str) -> str:
    return re.sub(r"[^a-z0-9]+", " ", s.lower()).strip()


def split_camel(role: str) -> str:
    """'OlderPerson' → 'Older Person' (chỉ để so khớp; câu gốc giữ nguyên)."""
    return re.sub(r"(?<=[a-z])(?=[A-Z])", " ", role).strip()


def parse_story(text: str) -> dict:
    """Tách sơ bộ vai trò / hành động / tài nguyên. Trả về chuỗi rỗng khi không tách được."""
    m = _STORY.match(text)
    if not m:
        return {"role": "", "action": "", "resource": "", "extra_actions": [], "negated": False}
    role = split_camel(m.group("role").strip())
    rest = m.group("rest").strip()
    prev = None
    while prev != rest:  # bỏ lần lượt "be able to", "automatically"… ở đầu
        prev, rest = rest, _MODAL_PREFIX.sub("", rest)
    if _HAVE_ACCESS.match(rest):
        rest = "access " + _HAVE_ACCESS.sub("", rest)
    parts = rest.split(maxsplit=1)
    action = parts[0].lower().strip(".,;:") if parts else ""
    tail = parts[1] if len(parts) > 1 else ""
    # cụm động từ: "look up books" → hành động "look up"
    nxt = tail.split(maxsplit=1)
    if nxt and nxt[0].lower() in _PHRASAL_PARTICLES:
        action, tail = f"{action} {nxt[0].lower()}", (nxt[1] if len(nxt) > 1 else "")
    # bị động: "be notified about X" → hành động "be notified"
    elif action in {"be", "get"} and nxt and re.fullmatch(r"\w+(?:ed|en)", nxt[0], re.IGNORECASE):
        action, tail = f"{action} {nxt[0].lower()}", (nxt[1] if len(nxt) > 1 else "")
    # động từ nối tiếp: "edit and delete ads" → hành động phụ "delete", tài nguyên "ads"
    extra = []
    while True:
        mv = _MORE_VERBS.match(" " + tail if not tail.startswith((",", "/")) else tail)
        if not mv or mv.group("verb").lower() not in PERMISSION_VERBS:
            break
        extra.append(mv.group("verb").lower())
        tail = (" " + tail if not tail.startswith((",", "/")) else tail)[mv.end():]
    # thêm 1 dấu cách để ranh giới khớp cả khi tài nguyên bắt đầu bằng "when …", "until …"
    padded = " " + tail
    cut = _PURPOSE_BOUNDARY.search(padded)
    resource = padded[: cut.start()] if cut else padded
    resource = _LEADING_DET.sub("", resource.strip()).strip(" .,;:\"'")
    return {"role": role, "action": action, "resource": resource, "extra_actions": extra,
            "negated": bool(m.group("neg"))}


def relevance(parsed: dict) -> tuple[bool, str]:
    if not parsed["role"]:
        return False, "không khớp mẫu 'As a …, I want …'"
    if parsed["action"].split()[0] not in PERMISSION_VERBS if parsed["action"] else True:
        return False, f"hành động '{parsed['action']}' không phải thao tác trên dữ liệu"
    if not parsed["resource"]:
        return False, "không tách được tài nguyên"
    if len(parsed["resource"].split()) > 6:
        return True, "có thao tác trên dữ liệu; tài nguyên dài, cần rà tay"
    return True, "có thao tác trên dữ liệu"


def read_sources(raw_dir: Path) -> list[dict]:
    items = []
    for path in sorted((raw_dir / "dalpiaz").glob("*.txt")):
        project = path.stem
        items += _read_txt(path, "dalpiaz", project, DALPIAZ_DOMAINS.get(project, "unknown"))
    for path in sorted((raw_dir / "library-restaurant").glob("*.txt")):
        project = path.stem
        items += _read_txt(path, "scout-zenodo-7529130", project, LIBRES_DOMAINS.get(project, "unknown"))
    return items


def _read_txt(path: Path, source: str, project: str, domain: str) -> list[dict]:
    out = []
    for line_no, line in enumerate(path.read_text(encoding="utf-8", errors="replace").splitlines(), 1):
        text = clean_text(line)
        if re.match(r"^\W*as\s+an?\s", text, re.IGNORECASE):
            out.append({"source": source, "project": project, "domain": domain, "line": line_no, "user_story": text})
    return out


def main() -> None:
    parser = argparse.ArgumentParser(description="Chuẩn bị User Story từ nguồn ngoài (bước 1)")
    parser.add_argument("--raw-dir", default="data/raw")
    parser.add_argument("--existing", default="data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json")
    parser.add_argument("--output", default="data/interim/external_stories.json")
    args = parser.parse_args()

    items = read_sources(Path(args.raw_dir))
    seen: dict[str, str] = {}
    existing = Path(args.existing)
    if existing.exists():
        for it in json.loads(existing.read_text(encoding="utf-8")):
            seen[dedup_key(it["user_story"])] = f"dataset 200 mẫu ({it['id']})"

    records, stats = [], Counter()
    per_domain: dict[str, Counter] = {}
    counters: Counter = Counter()
    for it in items:
        d = per_domain.setdefault(it["domain"], Counter())
        d["đọc"] += 1
        key = dedup_key(it["user_story"])
        if key in seen:
            stats[f"trùng với {seen[key].split(' (')[0]}" if seen[key].startswith("dataset") else "trùng câu khác"] += 1
            d["trùng"] += 1
            continue
        counters[it["project"]] += 1
        rid = f"{it['project']}_{counters[it['project']]:03d}"
        seen[key] = rid
        parsed = parse_story(it["user_story"])
        ok, reason = relevance(parsed)
        text = it["user_story"]
        records.append({
            "id": rid,
            **it,
            "role_guess": parsed["role"],
            "action_guess": parsed["action"],
            "resource_guess": parsed["resource"],
            "extra_actions": parsed["extra_actions"],
            "access_relevant": ok,
            "reason": reason,
            "has_scope_word": bool(_SCOPE.search(text)),
            "has_negation": bool(_NEGATION.search(text)),
            "has_condition": bool(_CONDITION.search(text)),
        })
        d["giữ"] += 1
        d["nói về quyền"] += int(ok)

    out = Path(args.output)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(records, ensure_ascii=False, indent=1), encoding="utf-8")

    relevant = [r for r in records if r["access_relevant"]]
    print(f"Đọc {len(items)} câu → giữ {len(records)} sau khi loại trùng → {len(relevant)} câu nói về quyền")
    print("Loại trùng:", dict(stats))
    print(f"\n{'lĩnh vực':24}{'đọc':>6}{'trùng':>7}{'giữ':>6}{'nói về quyền':>14}")
    for dom, c in sorted(per_domain.items(), key=lambda x: -x[1]["nói về quyền"]):
        print(f"{dom:24}{c['đọc']:>6}{c['trùng']:>7}{c['giữ']:>6}{c['nói về quyền']:>14}")
    print("\nLý do bị loại:", Counter(r["reason"].split("'")[0] for r in records if not r["access_relevant"]).most_common())
    print("Câu nói về quyền có: từ phạm vi", sum(r["has_scope_word"] for r in relevant),
          "| phủ định", sum(r["has_negation"] for r in relevant), "| điều kiện", sum(r["has_condition"] for r in relevant))
    print("Hành động phổ biến:", Counter(r["action_guess"] for r in relevant).most_common(15))
    print(f"\nĐã ghi {out}")


if __name__ == "__main__":
    main()
