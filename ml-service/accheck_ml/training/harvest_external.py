"""
Bước 1b — sơ chế toàn bộ nguồn ngoài đã tải bằng fetch_sources.py (data/raw/external/<slug>/).

Làm gì (chỉ sơ chế, chưa gán nhãn BIO):
  1. Bóc chữ từ mọi định dạng: csv/tsv, xlsx/ods, parquet, json/jsonl, docx, doc, pdf, html/xml, rtf, txt/md,
     kể cả file nằm trong zip/rar lồng nhau. Khối chữ trùng hệt nhau (vd. prompt lặp ở log chat) chỉ xử lý 1 lần.
  2. Tách câu: nối dòng bị ngắt giữa câu, tách theo dấu câu, bỏ số thứ tự / mã yêu cầu ở đầu câu.
  3. Nhận dạng loại câu:
       story       — "As a/an <vai trò>, I want/need/can/cannot …"
       requirement — "<chủ ngữ> shall/must/should/can/may/is allowed to …" (gồm cả chính sách phân quyền NL-ACP)
     Câu khác (tiêu đề, số liệu, câu văn bài báo…) bị bỏ.
  4. Làm sạch: chuẩn hóa Unicode/khoảng trắng/dấu nháy, bỏ câu quá ngắn/dài, câu không phải tiếng Anh,
     câu còn chỗ trống mẫu ("As a <role>…", "[type of user]").
  5. Loại trùng: trong cùng nguồn, giữa các nguồn (giữ bản ở nguồn có giấy phép rõ nhất, ghi lại các
     nguồn khác vào also_in) và với dữ liệu đã có (dataset 200 mẫu, CMS/e-commerce gốc, external_stories).
  6. Gắn nhãn phụ: lĩnh vực (từ khóa câu → đa số trong file → khai báo trong sources.json), giấy phép và
     mức dùng được (train / restricted / unknown), dữ liệu do máy sinh (generated).
  7. Tách sơ bộ vai trò / hành động / tài nguyên (dùng lại parse_story) và đánh dấu câu nói về phân quyền
     (access_relevant) kèm lý do — để rà tay trước khi gán nhãn.

Đầu ra:
  data/interim/harvest_sentences.jsonl   mỗi dòng 1 câu đã sơ chế
  data/interim/harvest_report.json       thống kê theo nguồn / lĩnh vực / loại câu, file bỏ qua

Cần thêm: pandas, pyarrow, openpyxl, odfpy, python-docx (requirements-train.txt) và các lệnh hệ thống
pdftotext (poppler-utils), catdoc, bsdtar (libarchive-tools). Thiếu lệnh nào thì định dạng đó bị bỏ qua
và ghi vào báo cáo. Dữ liệu tải về là dữ liệu lạ: nên chạy trong container, ví dụ:

  docker run --rm -v "$PWD":/app -w /app python:3.12-slim sh -c "
    apt-get update -qq && apt-get install -y -qq poppler-utils catdoc libarchive-tools >/dev/null &&
    pip install -q pandas pyarrow openpyxl odfpy python-docx &&
    python -m accheck_ml.training.harvest_external"
"""
from __future__ import annotations

import argparse
import hashlib
import html
import io
import json
import re
import shutil
import subprocess
import tempfile
import zipfile
from collections import Counter, defaultdict
from pathlib import Path

from accheck_ml.training.prepare_external_stories import (
    PERMISSION_VERBS,
    clean_text,
    dedup_key,
    parse_story,
    relevance,
)

# ====================================================================================================
# 1. Bóc chữ
# ====================================================================================================
TEXT_EXT = {"txt", "md", "text"}
SKIP_EXT = {"png", "jpg", "jpeg", "gif", "svg", "py", "ipynb", "xsd", "nt", "drawio", "uxf", "pkl", "gz", "npy",
            "h5", "bin", "pt", "pth", "cff", "gitattributes", "gitignore", "license", "yml", "yaml", "toml",
            "wsd", "r", "sh", "js", "css", "log"}
MAX_INNER = 200_000_000  # bỏ file trong archive > 200 MB


# Chú thích có sẵn trong nguồn (câu + nhãn chủ thể/hành động/tài nguyên…) được gom riêng để dùng ở bước gán nhãn
ANNOTATIONS: list[dict] = []
_ANN_KEYS = {"subject", "subjects", "action", "actions", "resource", "resources", "policy", "policies", "acp",
             "decision", "label", "entities", "attributes", "temporal_gold", "spatial_gold"}


def _strings(obj, out: list[str], where: str = "") -> None:
    """Gom mọi chuỗi trong JSON / cell parquet lồng nhau; object có 'sentence' + nhãn → ANNOTATIONS."""
    if isinstance(obj, str):
        out.append(obj)
    elif isinstance(obj, dict):
        sent = obj.get("sentence") or obj.get("Sentence")
        if isinstance(sent, str) and _ANN_KEYS & {k.lower() for k in obj}:
            ANNOTATIONS.append({"file": where, "task": "annotated-sentence", "sentence": clean_text(sent),
                                "labels": {k: v for k, v in obj.items() if k.lower() != "sentence"}})
        for v in obj.values():
            _strings(v, out, where)
    elif isinstance(obj, (list, tuple)):
        for v in obj:
            _strings(v, out, where)
    elif hasattr(obj, "tolist"):  # numpy array
        _strings(obj.tolist(), out, where)


_CHAT_SENT = re.compile(r"^(?:Sentence|NLACP)\s*:\s*(.+)$", re.MULTILINE)
_CHAT_POLICY = re.compile(r"^Policy\s*:\s*(.+)$", re.MULTILINE)


def _chat(df, where: str) -> list[str]:
    """Bộ dữ liệu dạng hội thoại (system/user/assistant) như Sakuna: lấy câu sau 'Sentence:'/'NLACP:' và
    đáp án của assistant (nhãn ACP 0/1, policy gold, hoặc kết luận kiểm tra policy)."""
    out = []
    for msgs in df["messages"].tolist():
        msgs = list(msgs)
        user = " ".join(m["content"] for m in msgs if m["role"] == "user")
        answer = " ".join(m["content"] for m in msgs if m["role"] == "assistant").strip()
        m = _CHAT_SENT.search(user)
        if not m:
            continue
        sent = m.group(1).strip()
        out.append(sent)
        pol = _CHAT_POLICY.search(user)
        if answer.startswith("Output:"):
            task, label = "acp-identification", answer.split(":", 1)[1].strip()
        elif answer.startswith("[{") and not pol:
            task, label = "acp-extraction", answer
        elif pol:
            task, label = "policy-verification", {"policy": pol.group(1).strip(), "verdict": answer}
        else:
            task, label = "policy-correction", answer
        ANNOTATIONS.append({"file": where, "task": task, "sentence": clean_text(sent), "labels": label})
    return out


def _cells(df) -> list[str]:
    out: list[str] = []
    for col in df.columns:
        _strings(str(col), out)
        for v in df[col].tolist():
            if v is not None and not (isinstance(v, float) and v != v):
                _strings(v if not isinstance(v, (int, float)) else "", out)
    return out


def _run(cmd: list[str], data: bytes, suffix: str) -> str:
    with tempfile.NamedTemporaryFile(suffix=suffix) as f:
        f.write(data)
        f.flush()
        r = subprocess.run([*cmd, f.name, "-"] if cmd[0] == "pdftotext" else [*cmd, f.name],
                           capture_output=True, timeout=180)
        return r.stdout.decode("utf-8", "replace")


def extract(name: str, data: bytes, stats: Counter, depth: int = 0):
    """Sinh (đường dẫn trong nguồn, loại định dạng, [khối chữ])."""
    low = name.lower()
    ext = low.rsplit(".", 1)[-1] if "." in Path(low).name else ""
    try:
        if ext == "zip" and depth < 4:
            z = zipfile.ZipFile(io.BytesIO(data))
            for i in z.infolist():
                if i.is_dir() or "__macosx" in i.filename.lower() or Path(i.filename).name.startswith("."):
                    continue
                if i.file_size > MAX_INNER:
                    stats[f"bỏ: file trong zip > 200 MB ({i.filename})"] += 1
                    continue
                yield from extract(f"{name}/{i.filename}", z.read(i), stats, depth + 1)
            return
        if ext in ("rar", "7z", "tar", "tgz") and depth < 4:
            if not shutil.which("bsdtar"):
                stats[f"bỏ: thiếu bsdtar ({ext})"] += 1
                return
            with tempfile.TemporaryDirectory() as tmp:
                arc = Path(tmp) / f"a.{ext}"
                arc.write_bytes(data)
                out = Path(tmp) / "x"
                out.mkdir()
                subprocess.run(["bsdtar", "-xf", str(arc), "-C", str(out)], capture_output=True, timeout=180)
                for f in sorted(out.rglob("*")):
                    if f.is_file():
                        yield from extract(f"{name}/{f.relative_to(out)}", f.read_bytes(), stats, depth + 1)
            return
        if ext in ("csv", "tsv"):
            import pandas as pd
            df = pd.read_csv(io.BytesIO(data), sep=None, engine="python", dtype=str, on_bad_lines="skip",
                             encoding_errors="replace", header=None)
            yield name, "table", _cells(df)
            return
        if ext in ("xlsx", "xlsm", "xls", "ods"):
            import pandas as pd
            sheets = pd.read_excel(io.BytesIO(data), sheet_name=None, header=None, dtype=str)
            for sh, df in sheets.items():
                yield f"{name}[{sh}]", "table", _cells(df)
            return
        if ext == "parquet":
            import pandas as pd
            df = pd.read_parquet(io.BytesIO(data))
            if "messages" in df.columns:
                yield name, "chat", _chat(df, name)
            else:
                yield name, "table", _cells(df)
            return
        if ext in ("json", "jsonl"):
            t = data.decode("utf-8", "replace")
            out: list[str] = []
            try:
                _strings(json.loads(t), out, name)
            except json.JSONDecodeError:
                for line in t.splitlines():
                    try:
                        _strings(json.loads(line), out, name)
                    except json.JSONDecodeError:
                        out.append(line)
            yield name, "json", out
            return
        if ext == "docx":
            import docx
            d = docx.Document(io.BytesIO(data))
            parts = [p.text for p in d.paragraphs]
            parts += [c.text for tb in d.tables for r in tb.rows for c in r.cells]
            yield name, "document", ["\n".join(parts)]
            return
        if ext == "pdf":
            if not shutil.which("pdftotext"):
                stats["bỏ: thiếu pdftotext (pdf)"] += 1
                return
            yield name, "document", [_run(["pdftotext", "-enc", "UTF-8"], data, ".pdf")]
            return
        if ext == "doc":
            if not shutil.which("catdoc"):
                stats["bỏ: thiếu catdoc (doc)"] += 1
                return
            yield name, "document", [_run(["catdoc", "-w"], data, ".doc")]
            return
        if ext in ("html", "htm", "xml"):
            t = data.decode("utf-8", "replace")
            t = re.sub(r"(?is)<(script|style)\b.*?</\1>", " ", t)
            t = re.sub(r"(?i)<br\s*/?>|</(p|div|li|tr|h\d|text_body|req|title)>", "\n", t)
            yield name, "document", [html.unescape(re.sub(r"<[^>]+>", " ", t))]
            return
        if ext == "rtf":
            t = data.decode("latin-1", "replace")
            t = re.sub(r"\\par[d]?\b", "\n", t)
            t = re.sub(r"\\'[0-9a-f]{2}|\\[a-z]+-?\d* ?|[{}]", "", t)
            yield name, "document", [t]
            return
        if ext in TEXT_EXT or ext == "":
            if ext == "" and b"\x00" in data[:2000]:
                stats["bỏ: file nhị phân không đuôi"] += 1
                return
            yield name, "text", [data.decode("utf-8", "replace")]
            return
        if ext == "pptx":
            z = zipfile.ZipFile(io.BytesIO(data))
            parts = [re.sub(r"<[^>]+>", " ", z.read(n).decode("utf-8", "replace"))
                     for n in z.namelist() if n.startswith("ppt/slides/slide")]
            yield name, "document", ["\n".join(parts)]
            return
    except Exception as e:  # noqa: BLE001 — 1 file hỏng không làm dừng cả nguồn
        stats[f"lỗi đọc .{ext}: {type(e).__name__}"] += 1
        return
    stats[f"bỏ: định dạng .{ext or '?'}"] += 1


# ====================================================================================================
# 2. Tách câu
# ====================================================================================================
_LEAD = re.compile(
    r"^(?:[\s\-*•·>#|~_=]+|\(?\d+(?:\.\d+)*[.):]?\s+|\(?[a-z][.)]\s+|[A-Z]{1,8}[-_ ]?\d+(?:[.\-_]\d+)*[a-z]?\s*[:.)\-–]\s*"
    r"|\[[^\]]{1,20}\]\s*|(?:US|R|FR|NFR|REQ|UC)\s?\d+\s*|\"|'|“"
    r"|(?:Sentence|NLACP|Policy|Input|Requirement|Text|Story|User\s+story|Description)\s*:\s*)+",
    re.IGNORECASE,
)
# câu đã tách token kiểu "inbox , outbox ." → "inbox, outbox."
_DETOK = [(re.compile(r"\s+([,.;:!?%)\]])"), r"\1"), (re.compile(r"([(\[])\s+"), r"\1"),
          (re.compile(r"\s+(n't|'s|'re|'ve|'ll|'d|'m)\b"), r"\1")]
_SENT_SPLIT = re.compile(r"(?<=[.!?;])\s+(?=[\"'(]?[A-Z])")


def sentences(block: str) -> list[str]:
    block = block.replace("\r", "\n").replace("_x000D_", "\n")
    lines = [ln.strip() for ln in block.split("\n")]
    # nối dòng bị ngắt giữa câu (pdf, text bọc dòng): dòng trước không kết thúc bằng dấu câu, dòng sau viết thường
    merged: list[str] = []
    for ln in lines:
        if not ln:
            merged.append("")
            continue
        if merged and merged[-1] and not re.search(r"[.!?:;]$", merged[-1]) and re.match(r"^[a-z(]", ln):
            merged[-1] = merged[-1].rstrip("-") + ("" if merged[-1].endswith("-") else " ") + ln
        else:
            merged.append(ln)
    out = []
    for para in merged:
        if not para:
            continue
        for rx, rp in _DETOK:
            para = rx.sub(rp, para)
        for s in _SENT_SPLIT.split(para):
            s = clean_text(_LEAD.sub("", clean_text(s)))
            s = s.strip(" \"'”")
            if s:
                out.append(s)
    return out


# ====================================================================================================
# 3. Nhận dạng loại câu
# ====================================================================================================
_STORY_ANY = re.compile(
    r"\bas\s+an?\s+[^,.;:]{1,60}?,?\s+i\s+(?:want|need|would\s+like|wish|would\s+love|can|cannot|can\s+not|"
    r"must\s+not|should\s+not|may\s+not|am\s+not\s+allowed|am\s+able)\b", re.IGNORECASE)
_PLACEHOLDER = re.compile(r"[<{\[]\s*(?:role|user|type|persona|actor|goal|benefit|action|feature|who|what|why)"
                          r"|type of user|some goal|some reason|\bxxx\b|\.\.\.", re.IGNORECASE)
_MODAL = (r"shall\s+not|shall|must\s+not|must|should\s+not|should|cannot|can\s+not|can|may\s+not|may|will\s+not|will|"
          r"(?:is|are)\s+(?:not\s+)?(?:allowed|permitted|authori[sz]ed|able|entitled)\s+to|"
          r"(?:has|have)\s+(?:no\s+)?(?:read\s+|write\s+|full\s+|edit\s+)?access\s+to")
_REQ = re.compile(rf"^(?P<subj>(?:[A-Za-z][\w'/&-]*\s+){{0,7}}?[A-Za-z][\w'/&-]*)\s+(?P<modal>{_MODAL})\b\s*(?P<rest>.+)$",
                  re.IGNORECASE)
_BAD_SUBJ_HEAD = {
    "we", "you", "i", "it", "they", "he", "she", "this", "these", "those", "there", "that", "which", "what", "who",
    "one", "here", "such", "future", "our", "your", "if", "when", "how", "why", "where", "however", "thus", "also",
    "and", "or", "but", "so", "then", "each", "both", "please", "note", "answer", "output", "response",
}
_BAD_SUBJ_ANY = {
    "paper", "study", "studies", "author", "authors", "approach", "researchers", "participants", "participant",
    "method", "methods", "model", "models", "llm", "llms", "gpt", "prompt", "results", "result", "work", "analysis",
    "experiment", "survey", "respondents", "interviewee", "evaluation", "tool", "framework", "chatgpt", "assistant",
    "we", "you", "story", "stories", "criteria", "criterion", "question", "questions", "section", "figure", "table",
}
SYSTEM_WORDS = {
    "system", "systems", "application", "app", "software", "product", "platform", "website", "site", "service",
    "server", "tool", "portal", "database", "interface", "module", "component", "sub-systems", "subsystem",
    "subsystems", "program", "solution", "api", "device", "equipment", "it", "page", "screen", "dashboard", "network",
}
_ALLOW = re.compile(
    r"^(?:allow|enable|permit|let|authori[sz]e)s?\s+(?:the\s+|a\s+|an\s+|all\s+|only\s+|any\s+)?"
    r"(?P<role>[a-z][\w\s/&-]{1,40}?)\s+to\s+(?:be\s+able\s+to\s+)?(?P<rest>\w.+)$", re.IGNORECASE)
_NEG_MODAL = re.compile(r"not|cannot|no\s+", re.IGNORECASE)


def _is_english(s: str) -> bool:
    letters = [c for c in s if c.isalpha()]
    if len(letters) < 15 or sum(c.isascii() for c in letters) / len(letters) < 0.97:
        return False
    return bool(re.search(r"\b(the|a|an|to|of|and|i|be|can|in|for|my|all|is|are)\b", s, re.IGNORECASE))


def classify(s: str) -> tuple[str, str] | None:
    """Trả (loại câu, câu đã cắt gọn) hoặc None nếu bỏ."""
    words = s.split()
    if not 5 <= len(words) <= 70 or not _is_english(s) or "http" in s.lower():
        return None
    m = _STORY_ANY.search(s)
    if m and m.start() <= 40:
        story = s[m.start():]
        if _PLACEHOLDER.search(story[:80]):
            return None
        return "story", story[0].upper() + story[1:]
    if not s[0].isupper():
        return None
    r = _REQ.match(s)
    if not r:
        return None
    subj = r.group("subj").lower().split()
    if subj[0] in _BAD_SUBJ_HEAD or any(w in _BAD_SUBJ_ANY for w in subj):
        return None
    if r.group("modal").lower().startswith("will") and not any(w in SYSTEM_WORDS for w in subj):
        return None  # "will" chỉ coi là yêu cầu khi chủ ngữ là hệ thống
    return "requirement", s


_LEAD_ADV = {
    "nevertheless", "however", "then", "now", "also", "additionally", "currently", "moreover", "furthermore",
    "therefore", "otherwise", "finally", "first", "second", "next", "so", "thus", "in", "on", "at", "for", "after",
    "before", "when", "once", "from", "with", "within", "under", "during", "by", "as", "if", "similarly", "again",
    "today", "here", "obviously", "ideally", "normally", "usually", "typically", "generally", "besides", "instead",
}
_DET = {"the", "a", "an", "any", "each", "every", "all", "only", "its", "their", "his", "her"}


def clean_subject(subj: str) -> str:
    """'Nevertheless a student' → 'student'; 'In the first card the user' → 'user'; bỏ mạo từ đầu."""
    words = subj.split()
    if words and words[0].lower() in _LEAD_ADV:
        dets = [i for i, w in enumerate(words) if w.lower() in _DET]
        words = words[dets[-1] + 1:] if dets else words[1:]
    while words and words[0].lower() in _DET:
        words = words[1:]
    return " ".join(words)


def parse_requirement(s: str) -> dict:
    """Đưa câu yêu cầu về dạng story để dùng lại parse_story: role / action / resource / negated."""
    r = _REQ.match(s)
    subj = clean_subject(r.group("subj"))
    modal, rest = r.group("modal").lower(), r.group("rest")
    neg = bool(_NEG_MODAL.search(modal)) or bool(re.match(r"^not\s+", rest, re.IGNORECASE))
    rest = re.sub(r"^(?:not\s+|only\s+|also\s+|be\s+able\s+to\s+)+", "", rest, flags=re.IGNORECASE)
    if "access to" in modal:
        rest = "access " + rest
    is_system = any(w in SYSTEM_WORDS for w in subj.lower().split())
    via_allow = False
    # "X shall allow/enable <vai trò> to <hành động> …" → vai trò thật là người được cho phép
    a = _ALLOW.match(rest) or _ALLOW.match(re.sub(r"^(?:provide|give)s?\s+(?:the\s+)?", "", rest))
    if a:
        subj, rest, is_system, via_allow = clean_subject(a.group("role")), a.group("rest"), False, True
    pseudo = f"As a {subj}, I {'cannot' if neg else 'want to'} {rest}"
    p = parse_story(pseudo)
    p["subject_is_system"] = is_system
    p["via_allow"] = via_allow
    return p


HUMAN_ROLES = set("""
user users admin admins administrator administrators staff member members manager managers owner owners customer
customers client clients people person persons personnel team teams officer officers clerk clerks head heads chair
chairs chairman guest guests visitor visitors patient patients student students doctor doctors nurse nurses
physician physicians employee employees applicant applicants author authors editor editors reviewer reviewers
researcher researchers teacher teachers faculty lecturer lecturers professor professors instructor instructors parent
parents child children citizen citizens buyer buyers seller sellers vendor vendors supplier suppliers partner partners
agent agents representative representatives executive executives director directors supervisor supervisors auditor
auditors accountant accountants analyst analysts developer developers engineer engineers operator operators technician
technicians librarian librarians archivist archivists curator curators moderator moderators subscriber subscribers
participant participants attendee attendees volunteer volunteers contributor contributors maintainer maintainers tester
testers designer designers lead leads hcp hcps lhcp lhcps mhcp uap uaps pc everyone anyone nobody somebody someone
group groups role roles actor actors party parties individual individuals worker workers driver drivers passenger
passengers tenant tenants landlord landlords resident residents family caregiver caregivers pharmacist pharmacists
dispatcher dispatchers cashier cashiers waiter waiters chef chefs coordinator coordinators assistant assistants
secretary secretaries registrar registrars dean deans president presidents ceo cfo cto hr contractor contractors
consultant consultants intern interns trainee trainees learner learners pupil pupils guardian guardians holder holders
policyholder policyholders beneficiary beneficiaries claimant claimants insurer inspector inspectors investigator
investigators lawyer lawyers counsel judge judges registrant registrants requester requesters requestor approver
approvers player players viewer viewers reader readers writer writers poster organizer organizers organiser speaker
speakers host hosts admin-user superuser superusers sysadmin dba po pm qa it-staff physician-in-charge emt paramedic
""".split())
_HUMAN_SUFFIX = re.compile(r"(?:er|or|ist|ian|ant|ee|eer)s?$")
_NONHUMAN = set("""
server computer folder parameter container number order filter header footer buffer layer marker trigger cluster
register banner counter printer scanner browser router controller adapter handler monitor sensor processor generator
indicator selector error color colour vector factor sector mirror calendar character letter paper center centre
matter chapter other tracker scheduler uploader loader parser compiler timer after never either whether however
rather together ever under over transfer answer cancer tumor plant restaurant element constant variant instant
important relevant water power cover poster cursor editor-window detector simulator emulator connector descriptor
iterator interpreter calculator converter extractor validator translator receiver transmitter repeater
""".split())


def is_human_role(role: str) -> bool:
    role = re.split(r"\s+(?:using|with|who|that|which|in|from|at|on|of\s+the\s+system)\s+", role.lower())[0]
    words = re.findall(r"[a-z][a-z\-]*", role)
    if not words:
        return False
    head = words[words.index("of") - 1] if "of" in words[1:] else words[-1]
    if head in HUMAN_ROLES or any(w in HUMAN_ROLES for w in words[-2:]):
        return True
    return bool(_HUMAN_SUFFIX.search(head)) and head.rstrip("s") not in _NONHUMAN and head not in _NONHUMAN


_RES_TAIL = re.compile(r"(?:\s+(?:only|by|and|or|to|of|the|a|an|for|with|from|in|on|at|as|is|are|its|their))+$",
                       re.IGNORECASE)


# ====================================================================================================
# 4. Lĩnh vực
# ====================================================================================================
DOMAIN_KEYWORDS = {
    "healthcare": "patient doctor nurse physician hospital clinic clinician medical medication prescription diagnosis "
                  "health_record ehr emr pharmacist pharmacy caregiver therapist symptom lab_result vaccine covid ward "
                  "dermatolog surgeon treatment healthcare",
    "finance-banking": "bank banking account_balance loan credit_card debit transaction withdrawal atm teller investment "
                       "portfolio mortgage ledger accountant expense invoice billing spending budget financial finance",
    "hr": "employee hr human_resources payroll recruit recruiter applicant job_posting leave_request vacation "
          "timesheet salary onboarding personnel manager_approval",
    "education": "student teacher course lecturer professor instructor grade exam classroom school university enrol "
                 "enrollment enrolment curriculum tutor campus learner lesson quiz moodle syllabus faculty",
    "ecommerce": "cart checkout product catalog shop shopping merchant seller buyer wishlist coupon discount shipping "
                 "storefront nopcommerce webshop e-commerce ecommerce",
    "cms-publishing": "article blog cms webpage web_page editor wordpress drupal typo3 newsletter content_manager "
                      "publish_content site_manager page_content",
    "library": "library librarian book borrow catalogue isbn loan_period",
    "research-data": "dataset datasets repository metadata archivist archive researcher curator data_management_plan dmp "
                     "doi provenance digital_object collection research",
    "public-administration": "citizen government municipality council federal agency public_official voter election "
                             "tax ministry permit_application",
    "logistics-transport": "shipment delivery warehouse driver fleet logistics inventory freight courier route vehicle "
                           "parking transit bus train passenger",
    "travel-hospitality": "hotel booking reservation guest flight travel tourist trip itinerary airline",
    "restaurant": "restaurant menu waiter chef kitchen dish meal",
    "smart-home-iot": "sensor smart_home thermostat lights appliance iot alarm temperature smart_device home_automation",
    "software-devops": "repository_code build deploy deployment pipeline commit bug issue_tracker jira developer api "
                       "server cluster container release git devops",
    "project-management": "sprint backlog scrum_master product_owner epic story_point kanban task_board planning_poker "
                          "estimate team_member",
    "social-community": "friend follower profile chat forum community social_network timeline post_comment",
    "events": "event conference attendee ticket organizer speaker camp session venue",
    "real-estate": "property tenant landlord rent lease apartment",
    "insurance": "insurance policyholder claim premium underwriter",
    "legal-compliance": "legal lawyer compliance auditor regulation gdpr contract",
    "energy-utilities": "energy electricity meter utility solar grid water_supply",
    "agriculture": "farm farmer crop agricultur livestock harvest agronom",
    "citizen-science": "volunteer zooniverse citizen_scientist",
    "e-procurement": "procurement tender supplier purchase_order bid vendor",
    "aerospace-defense": "satellite spacecraft mission missile radar aircraft air_defense space_station",
    "cultural-heritage": "museum heritage exhibit artefact artifact gallery",
}
_DOMAIN_RE = {
    d: re.compile(r"\b(?:" + "|".join(re.escape(k).replace("_", r"[\s_-]") for k in kws.split()) + r")\w*", re.IGNORECASE)
    for d, kws in DOMAIN_KEYWORDS.items()
}


def domain_scores(text: str) -> Counter:
    c = Counter()
    for d, rx in _DOMAIN_RE.items():
        n = len({m.group(0).lower() for m in rx.finditer(text)})
        if n:
            c[d] = n
    return c


# ====================================================================================================
# 5. Giấy phép
# ====================================================================================================
_TRAIN_LIC = {"cc-by-4.0", "cc0-1.0", "cc-zero", "apache-2.0", "mit", "afl-3.0", "cc-by-sa-4.0", "bsd-3-clause"}


def license_use(lic: str | None) -> str:
    if not lic:
        return "unknown"
    lic = lic.lower()
    if lic in _TRAIN_LIC:
        return "train"
    if "nc" in lic or "gpl" in lic or "openrail" in lic:
        return "restricted"
    return "unknown"


_LIC_RANK = {"train": 0, "restricted": 1, "unknown": 2}


# ====================================================================================================
# main
# ====================================================================================================
def load_existing(paths: list[Path]) -> dict[str, str]:
    seen: dict[str, str] = {}
    for p in paths:
        if not p.exists():
            continue
        for it in json.loads(p.read_text(encoding="utf-8")):
            text = it.get("user_story") or it.get("Connextra") or ""
            if text:
                seen[dedup_key(clean_text(text))] = f"đã có ({p.name})"
    return seen


def main() -> None:
    ap = argparse.ArgumentParser(description="Sơ chế toàn bộ nguồn ngoài (data/raw/external)")
    ap.add_argument("--manifest", default="data/sources.json")
    ap.add_argument("--raw-dir", default="data/raw/external")
    ap.add_argument("--output", default="data/interim/harvest_sentences.jsonl")
    ap.add_argument("--report", default="data/interim/harvest_report.json")
    ap.add_argument("--annotations", default="data/interim/harvest_annotations.jsonl")
    ap.add_argument("--only", nargs="*")
    args = ap.parse_args()

    manifest = {s["slug"]: s for s in json.loads(Path(args.manifest).read_text(encoding="utf-8"))["sources"]}
    raw = Path(args.raw_dir)
    metas = {}
    for m in raw.glob("*/_source.json"):
        e = json.loads(m.read_text(encoding="utf-8"))
        if args.only and e["slug"] not in args.only:
            continue
        metas[e["slug"]] = e
    # Nguồn có giấy phép rõ ràng xử lý trước → bản giữ lại của câu trùng mang giấy phép tốt nhất
    order = sorted(metas, key=lambda s: (_LIC_RANK[license_use(metas[s].get("license"))], s))

    seen = load_existing([Path("data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json"),
                          Path("data/raw/user_stories_cms.json"), Path("data/raw/user_stories_ecommerce.json"),
                          Path("data/interim/external_stories.json")])
    kept: dict[str, dict] = {}
    seen_blocks: set[bytes] = set()
    per_src: dict[str, Counter] = {}
    skipped: dict[str, Counter] = {}

    for slug in order:
        meta, man = metas[slug], manifest.get(slug, {})
        lic = meta.get("license")
        st, sk = Counter(), Counter()
        per_src[slug], skipped[slug] = st, sk
        cands: list[dict] = []
        ann_start = len(ANNOTATIONS)
        for f in sorted((raw / slug).rglob("*")):
            if not f.is_file() or f.name.startswith("_") or f.suffix == ".part":
                continue
            ext = f.suffix.lower().lstrip(".")
            if ext in SKIP_EXT:
                sk[f"bỏ: định dạng .{ext}"] += 1
                continue
            for inner, fmt, blocks in extract(str(f.relative_to(raw / slug)), f.read_bytes(), sk):
                if inner.lower().rsplit(".", 1)[-1] in SKIP_EXT:
                    continue
                st["file"] += 1
                for b in blocks:
                    if not b or len(b) < 20:
                        continue
                    h = hashlib.blake2b(b.encode("utf-8", "replace"), digest_size=16).digest()
                    if h in seen_blocks:
                        st["khối chữ lặp"] += 1
                        continue
                    seen_blocks.add(h)
                    for s in sentences(b):
                        st["câu đọc"] += 1
                        c = classify(s)
                        if not c:
                            continue
                        kind, text = c
                        st[f"ứng viên {kind}"] += 1
                        cands.append({"kind": kind, "text": text, "file": inner, "format": fmt})

        for a in ANNOTATIONS[ann_start:]:
            a["source"], a["license"], a["license_use"] = slug, lic, license_use(lic)
        st["câu có chú thích sẵn"] = len(ANNOTATIONS) - ann_start

        # lĩnh vực: đa số trong file (+ gợi ý từ tên file) — tính trên ứng viên của nguồn này
        file_votes: dict[str, Counter] = defaultdict(Counter)
        for c in cands:
            sc = domain_scores(c["text"])
            c["_sc"] = sc
            if sc:
                file_votes[c["file"]][sc.most_common(1)[0][0]] += 1
        file_domain = {}
        for fname, votes in file_votes.items():
            hint = domain_scores(re.sub(r"[_\-/.]", " ", fname))
            for d, n in hint.items():
                votes[d] += 3 * n
            top, n = votes.most_common(1)[0]
            if n >= 3 and n / sum(votes.values()) >= 0.4:
                file_domain[fname] = top

        for c in cands:
            key = dedup_key(c["text"])
            if key in seen:
                prev = seen[key]
                if prev.startswith("đã có"):
                    st["trùng dữ liệu đã có"] += 1
                else:
                    st["trùng nguồn khác" if kept[prev]["source"] != slug else "trùng trong nguồn"] += 1
                    if kept[prev]["source"] != slug and slug not in kept[prev]["also_in"]:
                        kept[prev]["also_in"].append(slug)
                continue
            sc = c.pop("_sc")
            top = sc.most_common(2)
            strong = top[0][0] if top and top[0][1] >= 2 and (len(top) == 1 or top[0][1] > top[1][1]) else None
            weak = top[0][0] if top and (len(top) == 1 or top[0][1] > top[1][1]) else None
            if strong:
                dom, dsrc = strong, "từ khóa câu"
            elif c["file"] in file_domain:
                dom, dsrc = file_domain[c["file"]], "đa số trong file"
            elif man.get("domain"):
                dom, dsrc = man["domain"], "sources.json"
            elif weak:
                dom, dsrc = weak, "từ khóa câu (yếu)"
            else:
                dom, dsrc = "general", "không xác định"

            if c["kind"] == "story":
                p = parse_story(c["text"])
            else:
                p = parse_requirement(c["text"])
            p["resource"] = _RES_TAIL.sub("", p["resource"]).strip()
            if c["kind"] == "requirement" and p["subject_is_system"]:
                ok, reason = False, "chủ ngữ là hệ thống, không nêu vai trò"
            elif p["role"] and not is_human_role(p["role"]):
                ok, reason = False, "chủ ngữ không phải vai trò người dùng"
            else:
                ok, reason = relevance(p)
            rid = f"{slug}_{st['giữ'] + 1:05d}"
            seen[key] = rid
            st["giữ"] += 1
            st[f"giữ {c['kind']}"] += 1
            st["nói về quyền"] += int(ok)
            kept[rid] = {
                "id": rid, "text": c["text"], "kind": c["kind"],
                "source": slug, "source_kind": man.get("kind"), "file": c["file"], "format": c["format"],
                "license": lic, "license_use": license_use(lic), "generated": bool(man.get("generated")),
                "domain": dom, "domain_from": dsrc,
                "role_guess": p["role"], "action_guess": p["action"], "resource_guess": p["resource"],
                "extra_actions": p["extra_actions"], "negated": p["negated"], "via_allow": p.get("via_allow", False),
                "access_relevant": ok, "reason": reason,
                "has_condition": bool(re.search(r"\b(only\s+if|only\s+when|unless|provided\s+that|as\s+long\s+as)\b",
                                                c["text"], re.IGNORECASE)),
                "also_in": [],
            }
        print(f"{slug:38} file={st['file']:5} câu={st['câu đọc']:8} story={st['ứng viên story']:6} "
              f"req={st['ứng viên requirement']:6} giữ={st['giữ']:6} quyền={st['nói về quyền']:5}", flush=True)

    out = Path(args.output)
    out.parent.mkdir(parents=True, exist_ok=True)
    with open(out, "w", encoding="utf-8") as f:
        for r in kept.values():
            f.write(json.dumps(r, ensure_ascii=False) + "\n")

    # chú thích có sẵn: loại trùng theo (câu, nhiệm vụ, nhãn)
    ann_seen, ann_out = set(), []
    for a in ANNOTATIONS:
        k = (dedup_key(a["sentence"]), a["task"], json.dumps(a["labels"], sort_keys=True, ensure_ascii=False, default=str))
        if k not in ann_seen:
            ann_seen.add(k)
            ann_out.append(a)
    with open(args.annotations, "w", encoding="utf-8") as f:
        for a in ann_out:
            f.write(json.dumps(a, ensure_ascii=False, default=str) + "\n")

    recs = list(kept.values())
    rel = [r for r in recs if r["access_relevant"]]
    summary = {
        "tổng câu giữ": len(recs),
        "theo loại": dict(Counter(r["kind"] for r in recs)),
        "nói về quyền": len(rel),
        "nói về quyền theo loại": dict(Counter(r["kind"] for r in rel)),
        "nói về quyền theo giấy phép": dict(Counter(r["license_use"] for r in rel)),
        "nói về quyền do máy sinh": sum(r["generated"] for r in rel),
        "lĩnh vực (tất cả)": dict(Counter(r["domain"] for r in recs).most_common()),
        "lĩnh vực (nói về quyền)": dict(Counter(r["domain"] for r in rel).most_common()),
        "lĩnh vực lấy từ": dict(Counter(r["domain_from"] for r in recs)),
        "lý do không nói về quyền": dict(Counter(r["reason"].split("'")[0] for r in recs
                                                if not r["access_relevant"]).most_common()),
        "có phủ định": sum(r["negated"] for r in rel), "có điều kiện": sum(r["has_condition"] for r in rel),
        "hành động phổ biến": dict(Counter(r["action_guess"] for r in rel).most_common(25)),
        "chú thích có sẵn (không trùng)": len(ann_out),
        "chú thích theo nhiệm vụ": dict(Counter(a["task"] for a in ann_out)),
        "chú thích theo nguồn": dict(Counter(a["source"] for a in ann_out)),
    }
    report = {"summary": summary,
              "per_source": {s: dict(c) for s, c in per_src.items()},
              "skipped": {s: dict(c) for s, c in skipped.items() if c}}
    Path(args.report).write_text(json.dumps(report, ensure_ascii=False, indent=1), encoding="utf-8")
    print("\n" + json.dumps(summary, ensure_ascii=False, indent=1))
    print(f"\nĐã ghi {out} ({out.stat().st_size / 1e6:.1f} MB) và {args.report}")


if __name__ == "__main__":
    main()
