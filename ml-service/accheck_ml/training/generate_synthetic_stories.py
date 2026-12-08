"""
Sinh câu yêu cầu phân quyền theo mẫu, có nhãn BIO chính xác (nhãn vàng), để bù các nhãn hiếm.

Vì sao cần:
  - Dữ liệu thật có rất ít câu phạm vi (SCOPE), điều kiện (CONDITION), phủ định (EFFECT): mỗi loại ~380 câu train.
  - Câu được GHÉP từ các mảnh đã biết nghĩa nên vị trí từng thực thể là chính xác.

Nguyên tắc để câu hợp lý (khác bản cũ ghép ngẫu nhiên):
  - Mỗi (tài nguyên, hành động) khai báo rõ VAI TRÒ NÀO ĐƯỢC PHÉP. Câu cho phép chỉ chọn trong danh sách đó.
  - Câu phủ định chọn vai trò KHÔNG được phép ("Receptionists must not view medical records").
  - Phạm vi "own" chỉ dùng cho tài nguyên có chủ sở hữu (vd. payslips của nhân viên), "assigned" cho tài nguyên
    được giao (patient records được phân công)…
  - 6 dạng câu: Connextra ("As a …, I want to …") và 5 dạng requirement ("Nurses can …", "Only doctors may …",
    "The system shall allow tellers to …", "A teacher is allowed to …", "Receptionists must not …").

Lưu ý: origin = "synthetic-template" → CHỈ dùng để huấn luyện (build_expanded_dataset luôn xếp vào train),
không dùng để chấm điểm (chấm trên câu do chính mình đặt khuôn thì điểm ảo).

Chạy (từ thư mục ml-service):
  python -m accheck_ml.training.generate_synthetic_stories --per-domain 250 --seed 42
"""
from __future__ import annotations

import argparse
import json
import random
from collections import Counter
from pathlib import Path

from accheck_ml.training.generate_bio_labels import LABELS, char_span_to_token_labels, simple_tokenize

# resources: tài nguyên → {hành động: [vai trò được phép]}; owned: tài nguyên có chủ (dùng được "my/their own")
DOMAINS: dict[str, dict] = {
    "healthcare": {
        "roles": ["doctor", "nurse", "receptionist", "patient", "pharmacist", "lab technician", "hospital administrator"],
        "resources": {
            "medical records": {"view": ["doctor", "nurse", "patient"], "update": ["doctor"], "create": ["doctor"],
                                "export": ["hospital administrator"]},
            "prescriptions": {"create": ["doctor"], "view": ["doctor", "pharmacist", "patient"], "cancel": ["doctor"],
                              "dispense": ["pharmacist"]},
            "lab results": {"upload": ["lab technician"], "view": ["doctor", "nurse", "patient"], "approve": ["doctor"]},
            "appointments": {"book": ["patient", "receptionist"], "cancel": ["patient", "receptionist"],
                             "view": ["doctor", "nurse", "receptionist", "patient"]},
            "billing statements": {"view": ["patient", "receptionist"], "export": ["hospital administrator"]},
            "staff schedules": {"edit": ["hospital administrator"], "view": ["doctor", "nurse"]},
        },
        "owned": {"medical records", "prescriptions", "lab results", "appointments", "billing statements"},
        "assigned": {"medical records", "lab results", "appointments"},
        "conditions": {"the patient has given consent": ["medical records", "lab results", "prescriptions"],
                       "the doctor is assigned to the patient": ["medical records", "lab results", "prescriptions"],
                       "the record is not locked": ["medical records", "lab results"],
                       "the appointment is more than 24 hours away": ["appointments"],
                       "the invoice has been finalized": ["billing statements"],
                       "the roster for next month is still open": ["staff schedules"]},
        "purposes": ["I can follow up on the treatment", "the care team has accurate information"],
    },
    "banking": {
        "roles": ["teller", "customer", "loan officer", "branch manager", "auditor", "compliance officer"],
        "resources": {
            "account balances": {"view": ["customer", "teller", "branch manager"], "export": ["auditor"]},
            "transactions": {"view": ["customer", "teller", "auditor"], "approve": ["branch manager"],
                             "reverse": ["branch manager"], "export": ["auditor", "compliance officer"]},
            "loan applications": {"submit": ["customer"], "review": ["loan officer"], "approve": ["branch manager"],
                                  "reject": ["loan officer", "branch manager"]},
            "credit limits": {"view": ["customer", "loan officer"], "update": ["branch manager"]},
            "audit logs": {"view": ["auditor", "compliance officer"], "export": ["auditor"]},
            "customer profiles": {"view": ["teller", "loan officer"], "edit": ["teller"], "close": ["branch manager"]},
        },
        "owned": {"account balances", "transactions", "loan applications", "credit limits"},
        "assigned": {"loan applications", "customer profiles"},
        "conditions": {"the amount is under 50 million VND": ["transactions", "loan applications", "credit limits"],
                       "the customer has passed KYC verification": ["customer profiles", "loan applications", "account balances"],
                       "the application is still pending": ["loan applications"],
                       "two-factor authentication is completed": ["transactions", "account balances", "credit limits"],
                       "an audit is in progress": ["audit logs"]},
        "purposes": ["I can detect fraud early", "I can plan my spending"],
    },
    "hr": {
        "roles": ["employee", "HR officer", "line manager", "recruiter", "payroll specialist", "director"],
        "resources": {
            "payslips": {"view": ["employee", "payroll specialist"], "generate": ["payroll specialist"],
                         "download": ["employee"]},
            "leave requests": {"submit": ["employee"], "approve": ["line manager"], "reject": ["line manager"],
                               "cancel": ["employee"], "view": ["line manager", "HR officer"]},
            "job postings": {"create": ["recruiter"], "publish": ["recruiter", "HR officer"], "delete": ["HR officer"]},
            "candidate profiles": {"view": ["recruiter", "line manager"], "delete": ["HR officer"]},
            "salary data": {"view": ["payroll specialist", "director"], "update": ["payroll specialist"],
                            "export": ["director"]},
            "performance reviews": {"write": ["line manager"], "view": ["employee", "line manager", "HR officer"]},
        },
        "owned": {"payslips", "leave requests", "performance reviews"},
        "assigned": {"candidate profiles", "leave requests", "performance reviews"},
        "conditions": {"the employee reports to me": ["leave requests", "performance reviews", "salary data"],
                       "the leave balance is sufficient": ["leave requests"],
                       "the review period is open": ["performance reviews"],
                       "the payroll run is closed": ["payslips", "salary data"],
                       "the position has been approved by the director": ["job postings"],
                       "the candidate has applied to my opening": ["candidate profiles"]},
        "purposes": ["payroll is calculated correctly", "the company keeps accurate records"],
    },
    "education": {
        "roles": ["student", "teacher", "academic advisor", "department head", "registrar", "parent"],
        "resources": {
            "grades": {"view": ["student", "teacher", "parent", "academic advisor"], "update": ["teacher"],
                       "publish": ["teacher", "department head"]},
            "course materials": {"upload": ["teacher"], "view": ["student", "teacher"], "delete": ["teacher"]},
            "assignments": {"create": ["teacher"], "submit": ["student"], "grade": ["teacher"],
                            "view": ["student", "teacher"]},
            "exam schedules": {"view": ["student", "teacher", "parent"], "publish": ["registrar"],
                               "update": ["registrar"]},
            "transcripts": {"view": ["student", "academic advisor"], "issue": ["registrar"],
                            "download": ["student"]},
            "enrollment records": {"view": ["registrar", "academic advisor"], "cancel": ["registrar"]},
        },
        "owned": {"grades", "assignments", "transcripts", "enrollment records"},
        "assigned": {"assignments", "grades"},
        "conditions": {"the grading period is open": ["grades", "assignments"],
                       "the student is enrolled in my course": ["grades", "assignments", "course materials"],
                       "the deadline has not passed": ["assignments"],
                       "the exam results have been published": ["grades", "transcripts"],
                       "the semester has not started": ["exam schedules", "enrollment records"],
                       "all fees have been paid": ["transcripts", "enrollment records"]},
        "purposes": ["I can track my progress", "students receive feedback on time"],
    },
    "logistics": {
        "roles": ["warehouse staff", "driver", "dispatcher", "warehouse manager", "customer", "inventory auditor"],
        "resources": {
            "shipments": {"track": ["customer", "dispatcher"], "create": ["dispatcher"], "cancel": ["dispatcher"],
                          "view": ["driver", "dispatcher", "customer"]},
            "delivery routes": {"view": ["driver", "dispatcher"], "assign": ["dispatcher"], "update": ["dispatcher"]},
            "inventory levels": {"view": ["warehouse staff", "warehouse manager", "inventory auditor"],
                                 "update": ["warehouse staff"], "export": ["inventory auditor"]},
            "purchase orders": {"create": ["warehouse manager"], "approve": ["warehouse manager"],
                                "view": ["inventory auditor"]},
            "delivery proofs": {"upload": ["driver"], "view": ["dispatcher", "customer"]},
            "return requests": {"submit": ["customer"], "approve": ["warehouse manager"], "reject": ["warehouse manager"]},
        },
        "owned": {"shipments", "return requests", "delivery proofs"},
        "assigned": {"shipments", "delivery routes"},
        "conditions": {"the shipment has not left the warehouse": ["shipments"],
                       "the order is assigned to me": ["shipments", "delivery routes", "delivery proofs"],
                       "the stock count is completed": ["inventory levels"],
                       "the customer has confirmed the address": ["shipments", "delivery routes"],
                       "the budget has been approved": ["purchase orders"],
                       "the item was delivered within the last 30 days": ["return requests"]},
        "purposes": ["deliveries arrive on time", "stock levels stay accurate"],
    },
    "insurance": {
        "roles": ["policyholder", "claims adjuster", "underwriter", "insurance agent", "claims manager"],
        "resources": {
            "insurance policies": {"view": ["policyholder", "insurance agent"], "issue": ["underwriter"],
                                   "renew": ["policyholder", "insurance agent"], "cancel": ["underwriter"]},
            "claims": {"submit": ["policyholder"], "review": ["claims adjuster"], "approve": ["claims manager"],
                       "reject": ["claims manager"], "view": ["policyholder", "claims adjuster"]},
            "risk assessments": {"create": ["underwriter"], "view": ["underwriter", "claims manager"]},
            "premium invoices": {"view": ["policyholder"], "generate": ["insurance agent"]},
        },
        "owned": {"insurance policies", "claims", "premium invoices"},
        "assigned": {"claims", "risk assessments"},
        "conditions": {"the claim amount is below the auto-approval limit": ["claims"],
                       "the policy is active": ["insurance policies", "claims", "premium invoices"],
                       "the supporting documents are uploaded": ["claims", "risk assessments"],
                       "the claim is still open": ["claims"]},
        "purposes": ["claims are settled fairly", "I know what I am covered for"],
    },
    "government": {
        "roles": ["citizen", "clerk", "case officer", "department supervisor", "auditor"],
        "resources": {
            "permit applications": {"submit": ["citizen"], "review": ["case officer"], "approve": ["department supervisor"],
                                    "view": ["citizen", "clerk", "case officer"]},
            "tax records": {"view": ["citizen", "auditor"], "update": ["clerk"], "export": ["auditor"]},
            "public notices": {"publish": ["clerk"], "view": ["citizen"], "delete": ["department supervisor"]},
            "case files": {"view": ["case officer", "department supervisor"], "close": ["case officer"],
                           "archive": ["clerk"]},
        },
        "owned": {"permit applications", "tax records"},
        "assigned": {"case files", "permit applications"},
        "conditions": {"the application fee has been paid": ["permit applications"],
                       "the case is assigned to me": ["case files", "permit applications"],
                       "the tax year has been closed": ["tax records"],
                       "the supervisor has signed off": ["public notices", "case files", "permit applications"]},
        "purposes": ["the request is processed on time", "the records stay transparent"],
    },
    "hospitality": {
        "roles": ["guest", "receptionist", "housekeeper", "hotel manager", "booking agent"],
        "resources": {
            "reservations": {"create": ["guest", "receptionist", "booking agent"], "cancel": ["guest", "receptionist"],
                             "view": ["guest", "receptionist", "hotel manager"], "modify": ["receptionist"]},
            "room assignments": {"view": ["housekeeper", "receptionist"], "update": ["receptionist"]},
            "guest invoices": {"view": ["guest", "receptionist"], "refund": ["hotel manager"]},
            "room rates": {"view": ["booking agent", "receptionist"], "update": ["hotel manager"]},
        },
        "owned": {"reservations", "guest invoices"},
        "assigned": {"room assignments", "reservations"},
        "conditions": {"the check-in date is at least 48 hours away": ["reservations"],
                       "the guest has paid a deposit": ["reservations", "guest invoices"],
                       "the room has been inspected": ["room assignments"],
                       "the manager has approved the discount": ["room rates", "guest invoices"]},
        "purposes": ["I can plan my trip", "rooms are ready on time"],
    },
}

# điều kiện chung, hợp với mọi tài nguyên
GENERIC_CONDITIONS = ["the request has been approved by a manager", "it is within business hours",
                      "two-factor authentication is completed", "the account has been verified",
                      "a supervisor has signed off", "the record is not locked"]
# điều kiện thời gian / trạng thái tự mang từ dẫn (dạng hay gặp trong nhãn tác giả: "during business hours")
TIME_CONDITIONS = ["during business hours", "during normal working hours", "during the enrollment period",
                   "within 30 days of submission", "within 24 hours of creation", "before the reporting deadline",
                   "after the record has been approved", "while the case is still open", "until the review is completed",
                   "once the payment has been confirmed", "outside of scheduled maintenance windows",
                   "only during office hours", "only after a manager has approved the request"]
NEG_TIME_CONDITIONS = ["during the audit period", "after the record has been closed", "outside of business hours",
                       "before the review is completed", "while the account is suspended", "once the period has ended"]
COND_LEADS = ["only if", "only when", "provided that", "as long as", "if", "when", "after", "once"]
NEG_STORY = ["cannot", "must not", "should not be able to", "am not allowed to"]
NEG_REQ = ["must not", "cannot", "are not allowed to", "shall not", "may not"]
# kiểu câu: trọng số dồn vào phạm vi / điều kiện / phủ định (các nhãn đang thiếu)
KINDS = [("plain", 0.15), ("scope", 0.25), ("condition", 0.22), ("negation", 0.23), ("negation_condition", 0.10),
         ("purpose", 0.05)]
FORMS = [("story", 0.35), ("can", 0.2), ("only", 0.1), ("system", 0.15), ("allowed", 0.2)]


def article(word: str) -> str:
    first = word.split()[0]
    if first.isupper():  # viết tắt đọc theo chữ cái: "an HR officer", "a QA lead"
        return "an" if first[0] in "AEFHILMNORSX" else "a"
    return "an" if word[0].lower() in "aeiou" else "a"


def plural(role: str) -> str:
    head = role.split()[-1]
    if head in ("staff", "personnel"):
        return role
    if head.endswith("y") and head[-2] not in "aeiou":
        return role[:-1] + "ies"
    if head.endswith(("s", "sh", "ch", "x")):
        return role + "es"
    return role + "s"


def cap(s: str) -> str:
    return s[:1].upper() + s[1:]


class Builder:
    """Ghép câu từng mảnh, ghi lại vị trí ký tự của từng thực thể."""

    def __init__(self):
        self.text, self.spans = "", []

    def add(self, piece: str, label: str | None = None) -> "Builder":
        start = len(self.text)
        self.text += piece
        if label:
            self.spans.append((start, len(self.text), label))
        return self


def make_sentence(rng: random.Random, domain: str, kind: str, form: str) -> dict | None:
    d = DOMAINS[domain]
    resource = rng.choice(list(d["resources"]))
    action = rng.choice(list(d["resources"][resource]))
    allowed = d["resources"][resource][action]
    neg = kind.startswith("negation")
    pool = [r for r in d["roles"] if r not in allowed] if neg else allowed
    if not pool:
        return None
    role = rng.choice(pool)
    if form == "only" and neg:
        form = "can"  # "Only X must not …" vô nghĩa
    plural_form = form in ("can", "only", "system") or (form == "allowed" and neg)

    scope_phrase = scope = None
    if kind == "scope":
        opts = [("all", "all")]
        if resource in d["owned"]:
            opts.append(("my own" if form == "story" else "their own", "own"))
        if resource in d["assigned"]:
            opts.append(("assigned", "assigned"))
        scope_phrase, scope = rng.choice(opts)

    cond = None
    if kind in ("condition", "negation_condition"):
        if rng.random() < 0.4:
            cond = rng.choice(NEG_TIME_CONDITIONS if neg else TIME_CONDITIONS)
        else:
            lead = "unless" if kind == "negation_condition" else rng.choice(COND_LEADS)
            specific = [c for c, res in d["conditions"].items() if resource in res]
            options = specific * 3 + GENERIC_CONDITIONS if specific else GENERIC_CONDITIONS
            cond = f"{lead} {rng.choice(options)}"
        if form != "story":
            cond = cond.replace("assigned to me", "assigned to them").replace("reports to me", "reports to them") \
                       .replace("my course", "their course")
    # điều kiện đứng đầu câu ("If the patient has given consent, doctors can …") — không dùng với "only"/story
    front = bool(cond) and form in ("can", "system", "allowed") and not cond.startswith("only") and rng.random() < 0.3

    b = Builder()
    role_text = plural(role) if plural_form else role
    if form == "story":
        b.add(f"As {article(role)} ").add(role, "ROLE").add(", I ")
        if neg:
            b.add(rng.choice(NEG_STORY), "EFFECT").add(" ")
        else:
            b.add(rng.choice(["want to ", "want to be able to ", "would like to ", "need to "]))
    elif form == "system":
        if neg:
            b.add("The system ").add(rng.choice(["shall not", "must not"]), "EFFECT").add(" allow ")
        else:
            b.add(rng.choice(["The system shall allow ", "The system should allow ", "The application must allow "]))
        b.add(role_text, "ROLE").add(" to ")
    elif form == "only":
        b.add("Only ").add(role_text, "ROLE").add(f" {rng.choice(['can', 'may', 'are allowed to'])} ")
    elif form == "can":
        b.add(cap(role_text), "ROLE").add(" ")
        if neg:
            b.add(rng.choice(NEG_REQ), "EFFECT").add(" ")
        else:
            b.add(rng.choice(["can ", "may ", "are able to ", "should be able to "]))
    else:  # allowed
        if neg:
            b.add(cap(role_text), "ROLE").add(" ").add(rng.choice(["are not allowed to", "are not permitted to"]),
                                                        "EFFECT").add(" ")
        else:
            b.add(cap(article(role)) + " ").add(role, "ROLE").add(f" {rng.choice(['is allowed to', 'is permitted to'])} ")
    b.add(action, "ACTION").add(" ")
    if scope_phrase:
        b.add(scope_phrase, "SCOPE").add(" ")
    elif form == "story" or rng.random() < 0.5:
        b.add("the ")
    b.add(resource, "RESOURCE")

    if cond and not front:
        b.add(" ").add(cond, "CONDITION")
    if form == "story" and (kind == "purpose" or (kind == "scope" and rng.random() < 0.3)):
        b.add(f", so that {rng.choice(d['purposes'])}")
    b.add(".")
    if front:  # chèn điều kiện lên đầu, dời vị trí các span
        body = b.text[:1].lower() + b.text[1:]
        if b.text.split()[0][:2].isupper():  # "HR officers …" giữ nguyên chữ hoa viết tắt
            body = b.text
        prefix = cap(cond) + ", "
        b.spans = [(0, len(cond), "CONDITION")] + [(s0 + len(prefix), e0 + len(prefix), t) for s0, e0, t in b.spans]
        b.text = prefix + body
    pm = {"role": role, "action": action, "resource": resource, "effect": "Deny" if neg else "Allow",
          "scope": scope, "condition": cond}
    return {"user_story": b.text, "spans": sorted(b.spans), "pm": pm, "kind": kind, "form": form}


def main() -> None:
    parser = argparse.ArgumentParser(description="Sinh câu yêu cầu phân quyền theo mẫu (nhãn vàng)")
    parser.add_argument("--per-domain", type=int, default=250)
    parser.add_argument("--seed", type=int, default=42)
    parser.add_argument("--story-share", type=float, default=None,
                        help="tỉ lệ câu dạng story (mặc định 0.35); phần còn lại chia theo tỉ lệ các dạng requirement")
    parser.add_argument("--condition-boost", type=float, default=1.0,
                        help="nhân trọng số các kiểu câu có điều kiện (condition, negation_condition)")
    parser.add_argument("--stories-output", default="data/interim/synthetic_stories.json")
    parser.add_argument("--bio-output", default="data/interim/bio_synthetic_gold.json")
    args = parser.parse_args()

    rng = random.Random(args.seed)
    kinds, kw = zip(*KINDS)
    kw = tuple(w * args.condition_boost if k.endswith("condition") else w for k, w in zip(kinds, kw))
    forms, fw = zip(*FORMS)
    if args.story_share is not None:
        rest = sum(w for f, w in FORMS if f != "story")
        fw = tuple(args.story_share if f == "story" else w / rest * (1 - args.story_share) for f, w in FORMS)
    stories, bio, seen = [], [], set()
    for domain in DOMAINS:
        n, attempts = 0, 0
        while n < args.per_domain and attempts < args.per_domain * 50:
            attempts += 1
            s = make_sentence(rng, domain, rng.choices(kinds, kw)[0], rng.choices(forms, fw)[0])
            if not s or s["user_story"].lower() in seen:
                continue
            seen.add(s["user_story"].lower())
            n += 1
            rid = f"syn-{domain}_{n:03d}"
            stories.append({"id": rid, "origin": "synthetic-template", "domain": domain, "use_for_eval": False, **s})
            toks = simple_tokenize(s["user_story"])
            bio.append({
                "id": rid, "source_id": rid, "origin": "synthetic-template", "domain": domain,
                "kind": "story" if s["form"] == "story" else "requirement",
                "text": s["user_story"], "tokens": [t[0] for t in toks],
                "labels": char_span_to_token_labels(toks, s["spans"]), "review": [],
                "spans": [{"start": a, "end": e, "type": t, "text": s["user_story"][a:e]} for a, e, t in s["spans"]],
            })

    for path, payload in ((args.stories_output, stories),
                          (args.bio_output, {"label_list": LABELS, "num_records": len(bio), "records": bio})):
        Path(path).parent.mkdir(parents=True, exist_ok=True)
        Path(path).write_text(json.dumps(payload, ensure_ascii=False, indent=1), encoding="utf-8")

    print(f"Đã sinh {len(stories)} câu ({args.per_domain}/lĩnh vực, {len(DOMAINS)} lĩnh vực)")
    print("Theo kiểu câu:", dict(Counter(s["kind"] for s in stories)))
    print("Theo dạng câu:", dict(Counter(s["form"] for s in stories)))
    print("Thực thể:", dict(Counter(lab[2:] for r in bio for lab in r["labels"] if lab.startswith("B-"))))


if __name__ == "__main__":
    main()
