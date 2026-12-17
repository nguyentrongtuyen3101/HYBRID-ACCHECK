"""
Bước 2–5 — dựng bộ dữ liệu mở rộng từ kết quả sơ chế và gộp với dataset 200 mẫu ban đầu.

Đầu vào (đã có từ các bước trước):
  data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json   dataset gốc 200 mẫu (nhãn tay)
  data/processed/bio_token_labels.json                           BIO của dataset gốc
  data/interim/external_stories.json                             Dalpiaz + Library/Restaurant (prepare_external_stories)
  data/interim/harvest_sentences.jsonl                           103 nguồn ngoài đã sơ chế (harvest_external)
  data/interim/harvest_annotations.jsonl                         nhãn có sẵn của tác giả gốc (Sakuna, NLACP…)

Các bước:
  A. Chọn câu: chỉ câu nói về phân quyền, qua bộ lọc chất lượng (độ dài, ký tự lạ, vai trò/tài nguyên hợp lệ);
     nguồn orgaccess (LLM sinh, rập khuôn) chỉ lấy tối đa --orgaccess-cap câu.
  B. Nhãn BIO (13 nhãn như cũ):
       gold-projected — nhãn gốc của tác giả (subject/action/resource/condition, allow/deny) chiếu lên câu
       silver         — gán bằng luật (Connextra: generate_bio_labels; câu requirement: chiếu vai trò/hành động/
                        tài nguyên đã tách)
     Bản ghi thiếu ROLE/ACTION/RESOURCE hoặc tài nguyên > 6 từ → file cần rà (không đưa vào bộ train).
  C. Mẫu kiểm tra xung đột (cùng định dạng dataset 200: user_story, acceptance_criteria, permission_matrix,
     conflict_label, notes):
       sakuna-verification — cặp (câu, policy, kết luận) có sẵn của tác giả, đổi kết luận sang 6 nhãn của đề tài
       perturbation        — PM dựng từ chính nhãn BIO của câu (khớp hoàn toàn = Normal), rồi làm lệch có chủ đích
                             1 thuộc tính để tạo 5 loại xung đột (giống cách làm nửa synthetic của dataset 200)
  D. Chia train/val/test 80/10/10 theo câu (mọi biến thể của cùng 1 câu nằm cùng 1 phần → không rò rỉ).
     Dataset 200 gốc giữ nguyên làm tập test_core để so sánh với kết quả cũ.
  E. Gộp và ghi:
       data/processed/hybrid_accheck_dataset_merged.json     200 mẫu gốc + mẫu mới (thêm trường split, domain…)
       data/processed/bio_token_labels_merged.json           BIO gốc + BIO mới (thêm trường split, quality)
       data/interim/bio_needs_review.json                    bản ghi BIO cần người rà
       data/processed/merged_dataset_card.json               thống kê

Chỉ dùng thư viện chuẩn. Chạy (từ ml-service):  python -m accheck_ml.training.build_expanded_dataset
"""
from __future__ import annotations

import argparse
import ast
import hashlib
import json
import random
import re
from collections import Counter, defaultdict
from pathlib import Path

from accheck_ml.training.generate_bio_labels import (
    LABELS,
    _CONDITION_RE,
    _PURPOSE_CLAUSE,
    _SCOPE_PREFIX,
    _SCOPE_RE,
    char_span_to_token_labels,
    extract_spans_from_user_story,
    find_span_in_text,
    simple_tokenize,
)
from accheck_ml.services.extractor.entity_grouping import expand_roles, group_permissions
from accheck_ml.training.normalize_spans import normalize_spans
from accheck_ml.training.harvest_external import domain_scores, is_human_role
from accheck_ml.training.prepare_external_stories import PERMISSION_VERBS, dedup_key

CONFLICT_LABELS = ["Normal", "Missing Permission", "Action Conflict", "Effect Conflict", "Scope Conflict",
                   "Condition Conflict"]

# Phủ định đầy đủ hơn cho câu requirement ("shall not", "is not permitted to", "has no access")
_EFFECT_FULL = re.compile(
    r"\b(must\s+not|shall\s+not|cannot|can\s+not|can't|should\s+not|may\s+not|will\s+not|won't|"
    r"(?:must|may|can|shall|should|will)\s+never|"
    r"(?:is|are|am|be)\s+not\s+(?:allowed|permitted|authori[sz]ed|able|entitled)(?:\s+to|\s+for)?|"
    r"not\s+be\s+able\s+to|(?:is|are|be)\s+(?:prohibited|forbidden|barred)\s+(?:from|to)|"
    r"(?:has|have)\s+no\s+(?:access|permission|right)|no\s+longer\s+(?:able|allowed|permitted)\s+to|never)\b",
    re.IGNORECASE)

# Điều kiện: mệnh đề bắt đầu bằng từ dẫn, kéo tới dấu câu / mệnh đề mục đích / thực thể kế tiếp.
# Quy ước (cả nhãn luật lẫn nhãn tác giả): span CONDITION GỒM từ dẫn — "during business hours",
# "only when the patient confirms", "provided the customer has given consent".
_SUBJ = r"(?:the|a|an|they|he|she|it|this|that|their|his|her|its|all|both|there|i|we|you|someone|no)\b"
_COND_CUE = re.compile(
    r"(?<![\w-])(?:only\s+(?:if|when|during|after|before|while|until)|unless|as\s+long\s+as|"
    r"on\s+(?:the\s+)?condition\s+that|in\s+case|except\s+(?:when|if|during|for|where)|provided\s+(?:that\b|(?=" + _SUBJ + r"))|"
    r"if|when(?:ever)?|while|during|before|after(?!-)|until|once\s+(?=" + _SUBJ + r")|"
    r"outside\s+(?:of\s+)?(?=(?:the\s+|normal\s+|regular\s+|business|working|office|operating|school)\w*)|"
    r"within\s+(?=\d|(?:the\s+)?(?:first|last|same|business|working|office|a\s+period|\w+\s+(?:hours|days|minutes|weeks|months))))"
    r"(?![\w-])", re.IGNORECASE)
# "if" nghĩa "liệu" (I want to know if…) và "after" trong cụm động từ không phải điều kiện
_NOT_COND_BEFORE = re.compile(r"\b(?:know|see|check|determine|verify|ask|find\s+out|tell|decide|wonder|confirm|indicate|"
                              r"show|notified|alerted|look|even|as)\s*$", re.IGNORECASE)
_COND_STOP = re.compile(r"\s*(?:[,;:()]|\.(?:\s|$)|\s+so\s+that\b|\s+in\s+order\s+to\b|\s+for\s+the\s+purposes?\b|"
                        r"\s+then\b|\s+but\b|\s+whereas\b)|$", re.IGNORECASE)
_COND_BAD_END = {"a", "an", "the", "their", "his", "her", "its", "my", "to", "of", "and", "or", "is", "are", "be"}
_MODAL = re.compile(r"\b(?:can|may|must|should|shall|will|could|would)\b", re.IGNORECASE)


def find_condition(main: str, spans: list) -> tuple[int, int] | None:
    """Mệnh đề điều kiện đầu tiên không nằm trong ROLE/ACTION; dừng ở dấu câu hoặc thực thể kế tiếp."""
    hard = [(s, e) for s, e, t in spans if t in ("ROLE", "ACTION", "EFFECT")]
    for m in _COND_CUE.finditer(main):
        st = m.start()
        if any(s <= st < e for s, e in hard) or _NOT_COND_BEFORE.search(main[:st]):
            continue
        end = _COND_STOP.search(main, m.end()).start()
        nxt = [s for s, _, t in spans if t in ("ROLE", "ACTION", "EFFECT") and s > st]
        if nxt:
            end = min(end, min(nxt))
        end = st + len(main[st:end].rstrip(" ,"))
        words = main[st:end].split()
        if not 2 <= len(words) <= 20 or words[-1].lower() in _COND_BAD_END:
            continue
        if st > 0 and main[st].isupper() and main[:st].rstrip()[-1:] not in (".", ",", ";", ":", "("):
            continue  # "Join Before Host" — tên nút/màn hình viết hoa giữa câu
        if m.group(0).lower() == "while" and _MODAL.search(main[st:end]):
            continue  # "while students can attend…" — while nghĩa đối lập
        return st, end
    return None


def extend_condition(text: str, s: int, e: int) -> tuple[int, int]:
    """Nhãn điều kiện của tác giả thường thiếu từ dẫn ('customer has provided consent') → nới sang trái."""
    best = s
    for m in _COND_CUE.finditer(text[: s]):
        if not text[m.end(): s].strip(" ,"):
            best = m.start()
    return best, e


def h(s: str) -> int:
    return int(hashlib.sha1(s.encode("utf-8")).hexdigest()[:12], 16)


def split_of(text: str) -> str:
    return split_of_key(dedup_key(text))


def split_of_key(key: str) -> str:
    v = h("split:" + key) % 100
    return "train" if v < 80 else ("val" if v < 90 else "test")


def template_key(text: str, spans: list) -> str:
    """Khuôn câu: thay thực thể bằng tên nhãn. Câu cùng khuôn ('An HCP can view <RES>' / 'An LHCP can view <RES>')
    phải nằm cùng 1 phần, nếu không tập test chứa bản sao gần giống tập train."""
    t = text
    for s, e, typ in sorted(spans, key=lambda x: -x[0]):
        t = t[:s] + f" {typ} " + t[e:]
    return " ".join(w for w in re.findall(r"[a-z]+", t.lower()) if w not in ("a", "an", "the"))


# ====================================================================================================
# A. Chọn câu
# ====================================================================================================
_BAD_CHARS = re.compile(r"[`{}<>|\\=@#$^*~\[\]_]")
_BAD_RES_HEAD = {"and", "or", "to", "of", "that", "which", "it", "them", "this", "these", "those", "if", "when",
                 "whether", "how", "what", "who", "where", "why", "he", "she", "they", "we", "you", "i", "me",
                 "with", "from", "for", "by", "in", "on", "at", "as", "is", "are", "be", "not", "more", "some",
                 "into", "onto", "about", "up", "out", "over", "through", "anything", "something", "everything"}
# từ chức năng / động từ không thể nằm trong tên vai trò ("Everyone who", "Export Sample CSV So Users")
_ROLE_STOP = {"so", "that", "which", "who", "whom", "whose", "if", "when", "to", "can", "could", "should", "would",
              "will", "must", "may", "shall", "is", "are", "was", "were", "be", "it", "this", "there", "then", "not",
              "also", "only", "just", "please", "test", "verify", "behat", "while", "during", "unless", "once",
              "after", "before", "until", "whenever"}
_ROLE_BAD = {"attacker", "attackers", "anyone", "someone", "everyone", "nobody", "anybody", "everybody",
             "anonymoususer", "true", "false", "i", "one", "hacker", "hackers", "intruder", "intruders"}
_LABEL_PREFIX = re.compile(r"^(?:TRUE|FALSE)\s+")  # cột nhãn của genpy-nlacps dính vào đầu câu
# nhóm vai trò gần nghĩa: mẫu Missing Permission không được thay vai trò bằng vai trò cùng nhóm
_ROLE_SYN = [{"user", "member", "customer", "client", "visitor", "account holder", "end user", "shopper", "buyer"},
             {"admin", "administrator", "sysadmin", "superuser", "system administrator", "it administrator"},
             {"staff", "staff member", "employee", "worker", "personnel", "team member"},
             {"manager", "supervisor", "director", "head", "lead", "team lead"},
             {"doctor", "physician", "clinician", "hcp", "lhcp", "practitioner", "medical staff"},
             {"student", "learner", "pupil"}, {"teacher", "instructor", "lecturer", "faculty", "professor", "tutor"},
             {"owner", "creator", "author"}]


def role_group(role: str) -> int | None:
    r = role.lower().strip()
    r = re.sub(r"s$", "", r) if not r.endswith("ss") else r
    for i, g in enumerate(_ROLE_SYN):
        if r in g or r.split()[-1] in g:
            return i
    return None
_MODAL_IN = re.compile(r"\b(should|can|could|must|will|would|may|shall|be\s+able|is|are)\b", re.IGNORECASE)
# câu phải có dấu hiệu là yêu cầu/chính sách phân quyền (lọc câu tin tức, câu mô tả luồng)
_ACP_CUE = re.compile(r"\b(can|may|must|shall|should|allowed|permitted|able|access|cannot|authori[sz]ed|entitled|"
                      r"only|restricted|prohibited|grant(?:ed)?|deny|denied)\b", re.IGNORECASE)
_OK_VERBS = PERMISSION_VERBS | {"use", "determine", "approve", "authorize", "authorise", "modify", "audit", "sign",
                                "issue", "prescribe", "release", "administer", "transmit", "send", "disclose"}


def role_problem(role: str) -> str | None:
    words = role.lower().split()
    if not 1 <= len(words) <= 5 or re.search(r"\d", role):
        return "vai trò không hợp lệ"
    if set(words) & (_ROLE_STOP | _ROLE_BAD) or words[0].endswith("ly") or not is_human_role(role):
        return "vai trò không phải người dùng"
    return None


_RES_CUT = re.compile(
    r"\s+(?:that|which|who|whose|containing|based\s+on|regarding|around|as|but|either|into|onto|at|on|in|by|via|"
    r"using|for|with|without|within|so|than|from|across|between|including|such\s+as|like|where|when|whether|if|"
    r"until|to|and\s+(?=(?:" + "|".join(sorted(PERMISSION_VERBS)) + r")\b)|or\s+(?=(?:" + "|".join(sorted(PERMISSION_VERBS))
    + r")\b))\b", re.IGNORECASE)


def trim_resource(res: str) -> str:
    """Tài nguyên > 6 từ: cắt về cụm danh từ chính trước mệnh đề phụ / giới từ / động từ nối tiếp.
    'list of facilities that accept each type of waste' → 'list of facilities'."""
    if len(res.split()) <= 6:
        return res
    m = _RES_CUT.search(res)
    return res[: m.start()].strip(" ,") if m and m.start() > 0 else res


def quality_problem(text: str, role: str, resource: str) -> str | None:
    words = text.split()
    if not 5 <= len(words) <= 45:
        return "câu quá ngắn/dài"
    if _BAD_CHARS.search(text) or text.rstrip().endswith("?"):
        return "có ký tự lạ / là câu hỏi"
    if not role:
        return "vai trò không hợp lệ"
    prob = role_problem(role)
    if prob:
        return prob
    if not resource or not 1 <= len(resource.split()) <= 6:
        return "tài nguyên rỗng hoặc quá dài"
    if _MODAL_IN.search(resource):
        return "tài nguyên dính động từ"
    if resource.split()[0].lower() in _BAD_RES_HEAD:
        return "tài nguyên bắt đầu bằng từ chức năng"
    return None


def load_pool(args) -> tuple[list[dict], Counter]:
    rejected = Counter()
    pool = []
    rng = random.Random(7)
    orgaccess = []
    with open(args.harvest, encoding="utf-8") as f:
        for line in f:
            r = json.loads(line)
            if not r["access_relevant"]:
                continue
            r["text"] = _LABEL_PREFIX.sub("", r["text"])
            r["role_guess"] = _LABEL_PREFIX.sub("", r["role_guess"] or "")
            r["resource_guess"] = trim_resource(r["resource_guess"])
            prob = quality_problem(r["text"], r["role_guess"], r["resource_guess"])
            if prob:
                rejected[prob] += 1
                continue
            item = {
                "text": r["text"], "kind": r["kind"], "source": r["source"], "source_id": f"{r['source']}#{r['id']}",
                "file": r["file"], "domain": r["domain"], "license": r["license"], "license_use": r["license_use"],
                "generated": r["generated"], "role": r["role_guess"], "actions": [r["action_guess"], *r["extra_actions"]],
                "resource": r["resource_guess"],
            }
            (orgaccess if r["source"] == "hf-respai-orgaccess" else pool).append(item)
    rng.shuffle(orgaccess)
    rejected["orgaccess vượt hạn mức"] += max(0, len(orgaccess) - args.orgaccess_cap)
    pool += orgaccess[: args.orgaccess_cap]

    for r in json.loads(Path(args.external).read_text(encoding="utf-8")):
        if not r["access_relevant"]:
            continue
        r["resource_guess"] = trim_resource(r["resource_guess"])
        prob = quality_problem(r["user_story"], r["role_guess"], r["resource_guess"])
        if prob:
            rejected[prob] += 1
            continue
        pool.append({
            "text": r["user_story"], "kind": "story", "source": r["source"],
            "source_id": f"{r['source']}#{r['project']}:{r['line']}", "file": r["project"], "domain": r["domain"],
            "license": "cc-by-4.0", "license_use": "train", "generated": False, "role": r["role_guess"],
            "actions": [r["action_guess"], *r["extra_actions"]], "resource": r["resource_guess"],
        })
    return pool, rejected


# ====================================================================================================
# B. Nhãn BIO
# ====================================================================================================
def tail_spans(text: str, spans: list, effect_re=_EFFECT_FULL) -> list:
    """Phạm vi / điều kiện / phủ định trong mệnh đề chính (giống generate_bio_labels)."""
    cut = _PURPOSE_CLAUSE.search(text)
    main = text[: cut.start()] if cut else text
    act_end = max((e for _, e, t in spans if t == "ACTION"), default=0)
    res_end = max((e for _, e, t in spans if t == "RESOURCE"), default=len(main))
    m = _SCOPE_RE.search(main, act_end)
    if m and m.start() < res_end:
        spans.append((m.start(), m.end(), "SCOPE"))
    if not any(t == "CONDITION" for _, _, t in spans):
        c = find_condition(main, spans)
        if c:
            # tài nguyên nuốt điều kiện ("test results once they have returned") → cắt tài nguyên
            spans = [(s, min(e, s + len(text[s:c[0]].rstrip(" ,"))) if t == "RESOURCE" and s < c[0] < e else e, t)
                     for s, e, t in spans]
            spans = [sp for sp in spans if sp[1] > sp[0] and not (sp[2] == "RESOURCE" and c[0] <= sp[0] < c[1])]
            spans.append((*c, "CONDITION"))
    action_starts = [s for s, _, t in spans if t == "ACTION"]
    m = effect_re.search(main)
    if m and (not action_starts or m.start() < min(action_starts)) and not any(t == "EFFECT" for _, _, t in spans):
        spans.append((m.start(), m.end(), "EFFECT"))
    return spans


def silver_spans(it: dict) -> list:
    text = it["text"]
    if it["kind"] == "story":
        spans = []
        for s, e, t in extract_spans_from_user_story(text):
            if t == "RESOURCE" and len(text[s:e].split()) > 6:
                e = s + len(trim_resource(text[s:e]))
            spans.append((s, e, t))
        # bổ sung các dạng điều kiện / phủ định mà generate_bio_labels chưa có (during…, shall not…)
        return tail_spans(text, spans)
    spans = []
    r = find_span_in_text(text, it["role"])
    pos = 0
    if r:
        spans.append((*r, "ROLE"))
        pos = r[1]
    for verb in it["actions"]:
        a = find_span_in_text(text, verb, pos)
        if a:
            spans.append((*a, "ACTION"))
            pos = a[1]
    res = find_span_in_text(text, _SCOPE_PREFIX.sub("", it["resource"]), pos)
    if res:
        spans.append((*res, "RESOURCE"))
    return tail_spans(text, spans)


def _fuzzy(phrase: str) -> re.Pattern | None:
    """Nhãn gốc thường viết thường/số ít/nguyên mẫu ('data owner', 'sort') → khớp cả 'Data Owners', 'sorts'."""
    words = re.findall(r"[a-z0-9]+", phrase.lower())
    if not words or phrase.lower() in {"none", "null", ""}:
        return None
    parts = []
    for w in words:
        stem = w[:-1] if w.endswith("y") and len(w) > 3 else (w[:-1] if w.endswith("e") and len(w) > 4 else w)
        parts.append(re.escape(stem) + r"[a-z]{0,3}")
    return re.compile(r"(?<![a-z0-9])" + r"(?:['’]s)?[\s\-/]+(?:(?:the|a|an|of|'s)\s+)?".join(parts) + r"(?![a-z0-9])",
                      re.IGNORECASE)


def project(text: str, phrase: str, start: int = 0) -> tuple[int, int] | None:
    rx = _fuzzy(phrase)
    if not rx:
        return None
    m = rx.search(text, start) or rx.search(text)
    return (m.start(), m.end()) if m else None


def gold_spans(text: str, rules: list[dict]) -> list | None:
    """Chiếu các rule gold lên câu. Trả None nếu không chiếu được đủ vai trò / hành động / tài nguyên."""
    spans, kinds = [], set()
    for rule in rules:
        for key, lab in (("subject", "ROLE"), ("action", "ACTION"), ("resource", "RESOURCE"),
                         ("condition", "CONDITION")):
            val = rule.get(key)
            vals = val if isinstance(val, list) else [val]
            for v in vals:
                if not isinstance(v, str):
                    continue
                sp = project(text, v)
                if sp and lab == "CONDITION":
                    sp = extend_condition(text, *sp)
                if sp and not any(s < sp[1] and sp[0] < e for s, e, _ in spans):
                    spans.append((*sp, lab))
                    kinds.add(lab)
    if not {"ROLE", "ACTION", "RESOURCE"} <= kinds:
        return None
    spans.sort()
    if any(str(r.get("decision", "")).lower() == "deny" for r in rules):
        m = _EFFECT_FULL.search(text)
        if m:
            spans.append((m.start(), m.end(), "EFFECT"))
    return tail_spans(text, spans)


def clean_spans(spans: list) -> list:
    """Bỏ span trùng hệt nhau; SCOPE chồng lên thực thể khác ("patients assigned to them") thì bỏ SCOPE;
    các chồng lấn còn lại giữ span đứng trước."""
    out = []
    for sp in sorted(set(spans), key=lambda x: (x[2] == "SCOPE", x[0], -(x[1] - x[0]))):
        if any(sp[0] < o[1] and o[0] < sp[1] for o in out):
            continue
        out.append(sp)
    return sorted(out)


def bio_record(rid: str, text: str, spans: list, meta: dict) -> dict:
    # chuẩn hóa ranh giới theo quy ước gán nhãn (normalize_spans) — áp cho mọi câu mới, không áp cho bộ gốc test_core
    raw = clean_spans(spans)  # khuôn câu (chia train/test) tính từ span trước chuẩn hóa → cách chia không đổi
    spans = clean_spans(normalize_spans(text, raw))
    toks = simple_tokenize(text)
    labels = char_span_to_token_labels(toks, sorted(spans))
    kinds = {t for _, _, t in spans}
    review = [f"thiếu {k}" for k in ("ROLE", "ACTION", "RESOURCE") if k not in kinds]
    review += ["tài nguyên dài hơn 6 từ" for s, e, t in spans if t == "RESOURCE" and len(text[s:e].split()) > 6]
    return {"id": rid, **meta, "text": text, "tokens": [t[0] for t in toks], "labels": labels, "review": review,
            "spans": [{"start": s, "end": e, "type": t, "text": text[s:e]} for s, e, t in sorted(spans)],
            "_raw_spans": raw}


def parse_rules(labels) -> list[dict]:
    if isinstance(labels, list):
        return labels
    try:
        v = ast.literal_eval(labels) if isinstance(labels, str) else labels
    except (ValueError, SyntaxError):
        return []
    return v if isinstance(v, list) else []


def nlacp_rules(labels: dict) -> list[dict]:
    """annotated-sentence (NLACP-AttributeExtractor): subject/subjects, action/actions, object/resource(s)."""
    def vals(*keys):
        out = []
        for k in keys:
            v = labels.get(k)
            for x in v if isinstance(v, list) else [v]:
                if isinstance(x, str):
                    out.append(x)
                elif isinstance(x, dict):
                    out += [x[n] for n in ("role", "value", "text", "name", "action", "resource") if isinstance(x.get(n), str)][:1]
        return out
    subs, acts, ress = vals("subject", "subjects"), vals("action", "actions"), vals("object", "resource", "resources", "objects")
    return [{"subject": s, "action": a, "resource": r} for s in subs[:3] for a in acts[:3] for r in ress[:3]][:9]


# ====================================================================================================
# C. Mẫu kiểm tra xung đột
# ====================================================================================================
def title(s: str) -> str:
    return " ".join(w if w.isupper() and len(w) > 1 else w[:1].upper() + w[1:] for w in s.split())


SCOPE_MAP = {"own": "own", "my own": "own", "their own": "own", "assigned": "assigned", "all": "all", "any": "all",
             "every": "all"}
ACTION_CLASS = {
    "view": "view see access find check monitor look read browse search display list open retrieve query track",
    "edit": "edit modify customise customize set maintain update change manage configure rename correct",
    "create": "create generate add register build make submit upload enter post write record insert save define import",
    "delete": "delete remove cancel archive purge discard withdraw deactivate",
    "approve": "approve grant authorise authorize confirm validate verify accept review moderate reject publish",
    "export": "export download print share copy",
}
_ACT2CLS = {w: c for c, ws in ACTION_CLASS.items() for w in ws.split()}
ALT_CONDITIONS = [
    "Requires manager approval", "Only during business hours", "Only for records in their own department",
    "Requires supervisor sign-off", "Only after the request has been approved", "Only while the record is in draft status",
    "Requires two-person authorization", "Only for accounts they are assigned to",
]


def pm_rows_from_spans(text: str, spans: list) -> list[dict]:
    """Các dòng PM "đúng" của câu: mỗi quyền (ACTION + RESOURCE) 1 dòng, cùng cách ghép với DeBERTaExtractor
    (entity_grouping). User story → 1 dòng; câu requirement gộp nhiều quyền → nhiều dòng."""
    spans = sorted(spans)
    cond = next((text[s:e] for s, e, t in spans if t == "CONDITION"), None)
    rows = []
    for g in expand_roles(text, group_permissions(text, spans)):
        if not g["resource"]:
            continue
        sc = text[slice(*g["scope"])].lower() if g["scope"] else None
        if not g["role"]:
            continue
        rows.append({"role": title(text[slice(*g["role"])]), "action": text[slice(*g["action"])].lower(),
                     "resource": title(text[slice(*g["resource"])]), "effect": "Deny" if g["deny"] else "Allow",
                     "condition": cond, "scope": SCOPE_MAP.get(sc) if sc else None})
    return rows


def pm_from_spans(text: str, spans: list) -> dict | None:
    rows = pm_rows_from_spans(text, spans)
    return rows[0] if rows else None


def perturb(row: dict, label: str, key: str, roles_by_domain: dict, domain: str) -> tuple[dict, str] | None:
    r = dict(row)
    k = h(key)
    if label == "Normal":
        return r, "PM khớp với nội dung câu yêu cầu."
    if label == "Effect Conflict":
        r["effect"] = "Deny" if row["effect"] == "Allow" else "Allow"
        return r, (f"Câu yêu cầu {row['effect']} nhưng PM ghi {r['effect']} cho cùng vai trò, hành động, tài nguyên.")
    if label == "Action Conflict":
        cls = _ACT2CLS.get(row["action"].split()[0], row["action"])
        options = [c for c in ACTION_CLASS if c != cls]
        r["action"] = options[k % len(options)]
        return r, f"Câu yêu cầu hành động '{row['action']}' nhưng PM chỉ cấp '{r['action']}'."
    if label == "Condition Conflict":
        opts = [c for c in ALT_CONDITIONS if not row["condition"] or c.lower() != row["condition"].lower()]
        r["condition"] = opts[k % len(opts)]
        return r, ("PM đặt điều kiện '" + r["condition"] + "'" +
                   (f" khác với điều kiện trong câu ('{row['condition']}')." if row["condition"]
                    else " nhưng câu yêu cầu không nêu điều kiện này."))
    if label == "Scope Conflict":
        if not row["scope"]:
            return None
        r["scope"] = {"own": "all", "assigned": "all", "all": "own"}[row["scope"]]
        return r, f"Câu yêu cầu phạm vi '{row['scope']}' nhưng PM cấp phạm vi '{r['scope']}'."
    if label == "Missing Permission":
        head = row["role"].lower().split()[-1].rstrip("s")
        grp = role_group(row["role"])
        text_l = key.lower()

        def ok(x: str) -> bool:  # khác hẳn vai trò gốc: khác từ chính, khác nhóm nghĩa, không có mặt trong câu
            xl = x.lower()
            return (xl.split()[-1].rstrip("s") != head and (grp is None or role_group(x) != grp)
                    and xl.rstrip("s") not in text_l)
        cands = [x for x in roles_by_domain.get(domain, []) if ok(x)]
        if len(cands) < 5:
            cands = [x for x in roles_by_domain["*"] if ok(x)]
        r["role"] = cands[k % len(cands)]
        return r, f"PM chỉ cấp quyền cho '{r['role']}', không có dòng nào cho vai trò '{row['role']}' trong câu."
    return None


def _words(x: str) -> set[str]:
    return {w.rstrip("s") for w in re.findall(r"[a-z0-9]+", x.lower()) if w not in ("the", "a", "an", "of")}


def pick_distractors(row: dict, text: str, domain: str, pool: dict, key: str) -> list[dict]:
    """0–3 dòng PM của câu khác cùng lĩnh vực: vai trò khác hẳn (không chung từ, khác nhóm gần nghĩa, không có trong
    câu) và tài nguyên khác → không thể là dòng đúng của câu, chỉ làm ma trận giống thực tế (nhiều dòng)."""
    k = h("dis:" + key)
    n = [0, 1, 2, 2, 3][k % 5]
    cands = pool.get(domain) if len(pool.get(domain, [])) >= 30 else pool["*"]
    if not n or not cands:
        return []
    rw, grp, res_w, text_l = _words(row["role"]), role_group(row["role"]), _words(row["resource"]), text.lower()
    out, seen = [], set()
    for i in range(len(cands)):
        c = cands[(k // 5 + i * 7919) % len(cands)]
        if (_words(c["role"]) & rw or (grp is not None and role_group(c["role"]) == grp)
                or c["role"].lower().rstrip("s") in text_l or _words(c["resource"]) & res_w
                or (c["role"], c["resource"]) in seen):
            continue
        seen.add((c["role"], c["resource"]))
        out.append(dict(c))
        if len(out) == n:
            break
    return out


def pick_label(key: str, has_scope: bool) -> str:
    v = h("label:" + key) % 100
    if has_scope and v % 100 < 65:
        return "Scope Conflict"
    if v < 40:
        return "Normal"
    return ["Effect Conflict", "Action Conflict", "Condition Conflict", "Missing Permission"][(v - 40) // 15]


VERDICT_MAP = {
    "correct": "Normal",
    "allow_deny": "Effect Conflict",
    "incorrect_action": "Action Conflict",
    "incorrect_condition": "Condition Conflict", "missing_condition": "Condition Conflict",
    "missing_rule": "Missing Permission", "incorrect_subject": "Missing Permission",
    "mssing_subject": "Missing Permission", "missing_subject": "Missing Permission",
    "incorrect_resource": "Missing Permission", "missing_resource": "Missing Permission",
    "mssing_resource": "Missing Permission",
}
VERDICT_NOTE = {
    "correct": "Policy khớp với câu yêu cầu (nhãn gốc: correct).",
    "allow_deny": "Policy đảo allow/deny so với câu yêu cầu (nhãn gốc: allow_deny).",
    "incorrect_action": "Policy ghi sai hành động (nhãn gốc: incorrect_action).",
    "incorrect_condition": "Policy ghi sai điều kiện (nhãn gốc: incorrect_condition).",
    "missing_condition": "Policy thiếu điều kiện mà câu yêu cầu nêu (nhãn gốc: missing_condition).",
    "missing_rule": "Policy thiếu hẳn 1 rule mà câu yêu cầu cần (nhãn gốc: missing_rule).",
}


def sakuna_pm(rules: list[dict]) -> list[dict]:
    out = []
    for r in rules:
        cond = r.get("condition")
        out.append({"role": title(str(r.get("subject", ""))), "action": str(r.get("action", "")).lower(),
                    "resource": title(str(r.get("resource", ""))),
                    "effect": "Deny" if str(r.get("decision", "")).lower() == "deny" else "Allow",
                    "condition": None if not cond or str(cond).lower() == "none" else str(cond), "scope": None})
    return out


# ====================================================================================================
def main() -> None:
    ap = argparse.ArgumentParser(description="Dựng bộ dữ liệu mở rộng và gộp với dataset 200 mẫu")
    ap.add_argument("--base", default="data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json")
    ap.add_argument("--base-bio", default="data/processed/bio_token_labels.json")
    ap.add_argument("--external", default="data/interim/external_stories.json")
    ap.add_argument("--harvest", default="data/interim/harvest_sentences.jsonl")
    ap.add_argument("--annotations", default="data/interim/harvest_annotations.jsonl")
    ap.add_argument("--synthetic", default="data/interim/bio_synthetic_gold.json",
                    help="câu tổng hợp có nhãn vàng (generate_synthetic_stories) — chỉ dùng để train")
    ap.add_argument("--orgaccess-cap", type=int, default=1000)
    ap.add_argument("--out-dataset", default="data/processed/hybrid_accheck_dataset_merged.json")
    ap.add_argument("--out-bio", default="data/processed/bio_token_labels_merged.json")
    ap.add_argument("--out-review", default="data/interim/bio_needs_review.json")
    ap.add_argument("--out-card", default="data/processed/merged_dataset_card.json")
    args = ap.parse_args()

    base = json.loads(Path(args.base).read_text(encoding="utf-8"))
    base_keys = {dedup_key(x["user_story"]) for x in base}

    # ---------- A ----------
    pool, rejected = load_pool(args)
    print(f"[A] Chọn câu: giữ {len(pool)} câu; loại: {dict(rejected)}")

    # ---------- B ----------
    bio_by_key: dict[str, dict] = {}
    gold_n = Counter()
    anns = [json.loads(line) for line in open(args.annotations, encoding="utf-8")]
    for a in anns:
        if a["task"] in ("acp-extraction",) or (a["task"] == "policy-verification" and a["labels"]["verdict"] == "correct"):
            rules = parse_rules(a["labels"] if a["task"] == "acp-extraction" else a["labels"]["policy"])
        elif a["task"] == "annotated-sentence" and isinstance(a["labels"], dict):
            rules = nlacp_rules(a["labels"])
        else:
            continue
        text = _LABEL_PREFIX.sub("", a["sentence"])
        key = dedup_key(text)
        rules = [r for r in rules if str(r.get("subject", "none")).lower() != "none" and is_human_role(str(r.get("subject")))]
        if not rules or key in bio_by_key or key in base_keys or not 5 <= len(text.split()) <= 60:
            continue
        if not _ACP_CUE.search(text) or not any(str(r.get("action", "")).lower().split()[:1] and
                                                 str(r.get("action")).lower().split()[0] in _OK_VERBS for r in rules):
            gold_n["không phải câu phân quyền"] += 1
            continue  # câu tin tức / mô tả luồng, không phải chính sách phân quyền
        spans = gold_spans(text, rules)
        if not spans:
            gold_n["chiếu nhãn gốc thất bại"] += 1
            continue
        sc = domain_scores(text)
        bio_by_key[key] = bio_record(f"GOLD_{len(bio_by_key) + 1:05d}", text, spans, {
            "source_id": f"{a['source']}#{a['task']}", "origin": a["source"], "kind": "requirement",
            "domain": sc.most_common(1)[0][0] if sc else "general", "license_use": a["license_use"],
            "generated": False, "quality": "gold-projected"})
        gold_n["gold-projected"] += 1
    for it in pool:
        key = dedup_key(it["text"])
        if key in bio_by_key:
            continue
        spans = silver_spans(it)
        role_sp = next((it["text"][s:e] for s, e, t in spans if t == "ROLE"), "")
        res_sp = next((it["text"][s:e] for s, e, t in spans if t == "RESOURCE"), "")
        prob = quality_problem(it["text"], role_sp, res_sp) if role_sp and res_sp else None
        if prob:
            rejected[f"sau gán BIO: {prob}"] += 1
            continue
        bio_by_key[key] = bio_record(f"SLV_{len(bio_by_key) + 1:05d}", it["text"], spans, {
            "source_id": it["source_id"], "origin": it["source"], "kind": it["kind"], "domain": it["domain"],
            "license_use": it["license_use"], "generated": it["generated"], "quality": "silver"})
    n_syn = 0
    if args.synthetic and Path(args.synthetic).exists():
        for r in json.loads(Path(args.synthetic).read_text(encoding="utf-8"))["records"]:
            key = dedup_key(r["text"])
            if key in bio_by_key or key in base_keys:
                continue
            spans = [(x["start"], x["end"], x["type"]) for x in r["spans"]]
            bio_by_key[key] = bio_record(f"SYN_{n_syn + 1:05d}", r["text"], spans, {
                "source_id": r["id"], "origin": "synthetic-template", "kind": r.get("kind", "story"),
                "domain": r["domain"], "license_use": "train", "generated": True, "quality": "synthetic-gold"})
            n_syn += 1
    new_bio = list(bio_by_key.values())
    review = [r for r in new_bio if r["review"]]
    clean = [r for r in new_bio if not r["review"]]
    print(f"[B] BIO: {len(new_bio)} câu ({dict(gold_n)}, synthetic-gold {n_syn}); sạch {len(clean)}, "
          f"cần rà {len(review)}")

    # ---------- C ----------
    # vai trò thay thế cho mẫu "Missing Permission": chỉ lấy vai trò sạch, xuất hiện >= 2 lần
    role_count: dict[str, Counter] = defaultdict(Counter)
    for r in clean:
        if r["quality"] == "synthetic-gold":
            continue
        role = next((s["text"] for s in r["spans"] if s["type"] == "ROLE"), None)
        if role and len(role.split()) <= 3 and not role_problem(role):
            role_count[r["domain"]][title(role)] += 1
            role_count["*"][title(role)] += 1
    roles_by_domain = {d: sorted(x for x, n in c.items() if n >= 2) for d, c in role_count.items()}

    samples = []
    # nguồn dòng gây nhiễu: dòng PM "đúng" của các câu khác, theo lĩnh vực
    pm_pool: dict[str, list[dict]] = defaultdict(list)
    for r in clean:
        if r["quality"] == "synthetic-gold":
            continue
        row = pm_from_spans(r["text"], [(s["start"], s["end"], s["type"]) for s in r["spans"]])
        if row:
            pm_pool[r["domain"]].append(row)
            pm_pool["*"].append(row)
    # C1 — perturbation từ BIO sạch
    for r in clean:
        if r["quality"] == "synthetic-gold":
            continue  # câu tổng hợp chỉ dùng để train DeBERTa, không làm mẫu chấm điểm
        spans = [(s["start"], s["end"], s["type"]) for s in r["spans"]]
        rows = pm_rows_from_spans(r["text"], spans)
        if not rows:
            continue
        row = rows[0]
        label = pick_label(r["text"], bool(row["scope"]))
        out = perturb(row, label, r["text"], roles_by_domain, r["domain"])
        if not out:
            continue
        pm_row, note = out
        # câu nhiều quyền: biến đổi dòng chính; Missing đổi vai trò mọi dòng (câu không còn dòng nào cho vai trò gốc)
        rest = [dict(x, role=pm_row["role"]) if label == "Missing Permission" and x["role"] == row["role"] else dict(x)
                for x in rows[1:]]
        pm = pick_distractors(row, r["text"], r["domain"], pm_pool, r["text"])
        pos = h("pos:" + r["text"]) % (len(pm) + 1)
        pm[pos:pos] = [pm_row] + rest
        samples.append({
            "id": f"HX_{len(samples) + 1:06d}", "source_id": r["source_id"], "user_story": r["text"],
            "acceptance_criteria": [], "permission_matrix": pm, "conflict_label": label, "notes": note,
            "origin": r["origin"], "label_method": "perturbation", "bio_quality": r["quality"], "kind": r["kind"],
            "domain": r["domain"], "license_use": r["license_use"], "generated": r["generated"],
        })
    n_pert = len(samples)
    # C2 — cặp (câu, policy, kết luận) có sẵn của Sakuna
    by_sentence = defaultdict(list)
    for a in anns:
        if a["task"] == "policy-verification" and a["labels"]["verdict"] in VERDICT_MAP:
            by_sentence[dedup_key(a["sentence"])].append(a)
    skipped_sk = Counter()
    for key, items in by_sentence.items():
        if key in base_keys:
            continue
        ref = [a for a in items if a["labels"]["verdict"] == "correct"] or items
        ref_rules = parse_rules(ref[0]["labels"]["policy"])
        if not _ACP_CUE.search(items[0]["sentence"]):
            skipped_sk["không có dấu hiệu chính sách"] += 1
            continue
        if not any(is_human_role(str(r.get("subject", ""))) and str(r.get("subject", "")).lower() not in ("none", "system")
                   and str(r.get("action", "")).lower().split()[:1] and str(r.get("action")).lower().split()[0] in _OK_VERBS
                   for r in ref_rules):
            skipped_sk["chủ thể/hành động không phải phân quyền"] += 1
            continue
        # mỗi câu: correct, allow_deny, incorrect_action, 1 biến thể điều kiện, 1 biến thể thiếu quyền
        chosen, used = [], set()
        for a in sorted(items, key=lambda x: h(x["sentence"] + x["labels"]["verdict"] + x["labels"]["policy"])):
            lab = VERDICT_MAP[a["labels"]["verdict"]]
            if lab in used:
                continue
            rules = parse_rules(a["labels"]["policy"])
            pm = sakuna_pm(rules)
            if not pm:
                continue
            if lab != "Missing Permission" and any(x["role"].lower() in ("none", "") or x["resource"].lower() in ("none", "")
                                                   for x in pm):
                continue
            used.add(lab)
            chosen.append((a, lab, pm))
        for a, lab, pm in chosen:
            sc = domain_scores(a["sentence"])
            v = a["labels"]["verdict"]
            samples.append({
                "id": f"SK_{len(samples) - n_pert + 1:06d}", "source_id": f"{a['source']}#{v}",
                "user_story": a["sentence"], "acceptance_criteria": [], "permission_matrix": pm, "conflict_label": lab,
                "notes": VERDICT_NOTE.get(v, f"Policy sai/thiếu {v.split('_', 1)[-1]} → không có dòng PM khớp (nhãn gốc: {v})."),
                "origin": a["source"], "label_method": "source-verdict", "source_verdict": v, "kind": "requirement",
                "domain": sc.most_common(1)[0][0] if sc else "general", "license_use": a["license_use"],
                "generated": False,
            })
    print(f"[C] Mẫu kiểm tra xung đột: {n_pert} perturbation + {len(samples) - n_pert} từ kết luận gốc Sakuna; "
          f"bỏ câu Sakuna: {dict(skipped_sk)}")

    # ---------- D ----------
    # chia theo khuôn câu (không theo từng câu) để câu gần giống nhau không rơi vào cả train lẫn test
    split_by_key = {}
    for r in new_bio:
        if r["quality"] != "synthetic-gold":
            tk = template_key(r["text"], r["_raw_spans"])
            split_by_key[dedup_key(r["text"])] = split_of_key("tmpl:" + tk)
    for s in samples:
        s["split"] = split_by_key.get(dedup_key(s["user_story"])) or split_of(s["user_story"])
    for r in clean:
        r["split"] = "train" if r["quality"] == "synthetic-gold" else split_by_key[dedup_key(r["text"])]
    for x in base:
        x.setdefault("label_method", "manual")
        x["split"] = "test_core"
        x.setdefault("domain", "ecommerce" if "ecommerce" in x["source_id"] else "cms")
        x.setdefault("license_use", "train")

    # ---------- E ----------
    merged = base + samples
    Path(args.out_dataset).write_text(json.dumps(merged, ensure_ascii=False, indent=1), encoding="utf-8")

    base_bio = json.loads(Path(args.base_bio).read_text(encoding="utf-8"))["records"]
    for r in base_bio:
        r["split"], r["quality"] = "test_core", "silver-reviewed"
        r.pop("spans_debug", None)
    for r in clean:
        r.pop("_raw_spans", None)
    bio_all = base_bio + clean
    with open(args.out_bio, "w", encoding="utf-8") as f:
        json.dump({"label_list": LABELS, "num_records": len(bio_all), "records": bio_all}, f, ensure_ascii=False)
    Path(args.out_review).write_text(json.dumps(review, ensure_ascii=False, indent=1), encoding="utf-8")

    def tab(rows, key):
        return dict(Counter(key(x) for x in rows).most_common())
    card = {
        "dataset": {
            "tổng": len(merged), "gốc 200 (test_core)": len(base), "mới": len(samples),
            "theo split": tab(merged, lambda x: x["split"]),
            "nhãn (mới)": tab(samples, lambda x: x["conflict_label"]),
            "nhãn theo split (mới)": {sp: tab([x for x in samples if x["split"] == sp], lambda x: x["conflict_label"])
                                      for sp in ("train", "val", "test")},
            "cách gán nhãn (mới)": tab(samples, lambda x: x["label_method"]),
            "số dòng PM (mới)": dict(sorted(Counter(len(x["permission_matrix"]) for x in samples).items())),
            "lĩnh vực (mới)": tab(samples, lambda x: x["domain"]),
            "giấy phép (mới)": tab(samples, lambda x: x["license_use"]),
            "do máy sinh (mới)": sum(x["generated"] for x in samples),
            "nguồn (mới, top 25)": dict(Counter(x["origin"] for x in samples).most_common(25)),
        },
        "bio": {
            "tổng": len(bio_all), "gốc": len(base_bio), "mới sạch": len(clean), "cần rà": len(review),
            "chất lượng": tab(bio_all, lambda x: x["quality"]),
            "theo split": tab(bio_all, lambda x: x["split"]),
            "nhãn token (mới)": dict(Counter(l for r in clean for l in r["labels"] if l != "O").most_common()),
            "lý do cần rà": tab([f for r in review for f in r["review"]], lambda x: x),
        },
        "loại ở bước chọn câu": dict(rejected),
    }
    Path(args.out_card).write_text(json.dumps(card, ensure_ascii=False, indent=1), encoding="utf-8")
    print(json.dumps(card, ensure_ascii=False, indent=1))


if __name__ == "__main__":
    main()
