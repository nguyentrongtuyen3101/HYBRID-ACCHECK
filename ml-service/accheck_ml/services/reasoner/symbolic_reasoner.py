"""
Symbolic Conflict Detection — Hybrid-ACCheck.
"""
from __future__ import annotations

import re

from loguru import logger

from accheck_ml.core.config import get_settings

from accheck_ml.domain.enums.conflict import ArtifactSource, ConflictType
from accheck_ml.domain.entities.access_control import Conflict
from accheck_ml.services.aligner.base import AlignmentResult
from accheck_ml.services.acrg.graph import AccessControlRequirementGraph
from accheck_ml.services.reasoner.base import BaseReasoner

_ACTION_SYNONYMS = {
    "generate": "create",
    "add": "create",
    "register": "create",
    "build": "create",
    "see": "view",
    "access": "view",
    "find": "view",
    "check": "view",
    "monitor": "view",
    "look": "view",
    "read": "view",
    "modify": "edit",
    "customise": "edit",
    "customize": "edit",
    "set": "edit",
    "maintain": "edit",
    "update": "edit",
    "remove": "delete",
    "cancel": "delete",
    "grant": "approve",
    "authorise": "approve",
    "authorize": "approve",
    "confirm": "approve",
    "decline": "reject",
    "release": "publish",
    "allocate": "assign",
    "download": "export",
    "filter": "search",
    "administer": "manage",
}

_TRIVIAL_CONDITION_KEYWORDS = (
    "logged in",
    "log in",
    "login",
    "authenticated",
    "must be logged",
    "signed in",
    "sign in",
    "session",
)


def _normalize_action(action: str | None) -> str:
    if not action:
        return ""
    a = action.lower().strip().split()[0]
    return _ACTION_SYNONYMS.get(a, a)


_COND_STOP = {
    "only", "if", "when", "whenever", "while", "during", "before", "after", "until", "once", "unless", "provided",
    "that", "as", "long", "in", "case", "of", "the", "a", "an", "is", "are", "be", "been", "has", "have", "had",
    "it", "they", "their", "to", "for", "by", "on", "at", "and", "or", "with", "within", "outside", "requires",
}


def _cond_words(text: str) -> set[str]:
    words = re.findall(r"[a-z0-9]+", text.lower())
    out = set()
    for w in words:
        if w in _COND_STOP:
            continue
        for suf in ("ing", "ed", "es", "s"):
            if w.endswith(suf) and len(w) - len(suf) >= 3:
                w = w[: -len(suf)]
                break
        out.add(w)
    return out


# Cặp nhóm từ chỉ chiều ngược nhau: "before X" ≠ "after X", "during business hours" ≠ "outside business hours".
_COND_POLARITY = [
    ({"before", "until", "prior"}, {"after", "once", "since"}),
    ({"during", "inside", "while", "within"}, {"outside"}),
    ({"with"}, {"without"}),
    ({"if", "when", "whenever", "provided"}, {"unless", "except"}),
]
_NUM = re.compile(r"\d+(?:[.,]\d+)?")


def _opposite(a: str, b: str) -> bool:
    ta, tb = set(re.findall(r"[a-z]+", a.lower())), set(re.findall(r"[a-z]+", b.lower()))
    if any((ta & x and tb & y and not ta & y and not tb & x) or (ta & y and tb & x and not ta & x and not tb & y)
           for x, y in _COND_POLARITY):
        return True
    na, nb = set(_NUM.findall(a)), set(_NUM.findall(b))
    return bool(na and nb and not na & nb)  # "within 30 days" ≠ "within 14 days"


def condition_similarity(a: str, b: str) -> float:
    """Tỉ lệ từ nội dung trùng (overlap coefficient) — chịu được lệch ranh giới span ('during business hours'
    vs 'business hours'), khác với so sánh chuỗi tuyệt đối. Trả 0 nếu hai điều kiện ngược chiều
    (before/after, during/outside, with/without, if/unless) hoặc nêu số khác nhau."""
    if _opposite(a, b):
        return 0.0
    wa, wb = _cond_words(a), _cond_words(b)
    if not wa or not wb:
        return 1.0 if wa == wb else 0.0
    return len(wa & wb) / min(len(wa), len(wb))


def _is_trivial_condition(condition: str | None) -> bool:
    if not condition:
        return True
    c = condition.lower().strip()
    return any(kw in c for kw in _TRIVIAL_CONDITION_KEYWORDS)


class SymbolicReasoner(BaseReasoner):
    def __init__(self):
        settings = get_settings()
        self.cond_match = settings.CONDITION_MATCH_SIM
        self.cond_missing_in_pm = settings.CONDITION_MISSING_IN_PM
        self.missing_from_ac = settings.MISSING_FROM_AC
        self.scope_all_needs_mention = settings.SCOPE_ALL_REQUIRES_MENTION

    async def detect(
        self,
        alignment_results: list[AlignmentResult],
        acrg: AccessControlRequirementGraph,
    ) -> list[Conflict]:
        logger.info("[Reasoner] Running symbolic conflict detection")
        conflicts: list[Conflict] = []

        for ar in alignment_results:
            # Bỏ entity extract không đủ
            if not ar.extracted.role or not ar.extracted.action:
                continue

            if not ar.is_matched:
                # AC thường mô tả hành vi giao diện ("user sees an error message"), không phải yêu cầu cấp quyền:
                # chỉ coi là thiếu quyền khi không khớp dòng PM nào nếu thực thể đến từ user story.
                if ar.extracted.source == ArtifactSource.ACCEPTANCE_CRITERIA and not self.missing_from_ac:
                    continue
                conflicts.append(
                    Conflict(
                        conflict_type=ConflictType.MISSING_PERMISSION,
                        confidence=0.9,
                        explanation=(
                            f"US/AC yêu cầu quyền '{ar.extracted.action}' trên "
                            f"'{ar.extracted.resource}' cho role '{ar.extracted.role}' "
                            f"nhưng không tìm thấy dòng tương ứng trong Permission Matrix."
                        ),
                        evidence_us_ac=(
                            f"{ar.extracted.role} | {ar.extracted.action} | {ar.extracted.resource}"
                        ),
                        evidence_pm=None,
                        related_entities=[ar.extracted],
                    )
                )
                continue

            pm = ar.matched_pm_row
            if pm is None:
                continue

            if ar.extracted.effect and pm.effect and ar.extracted.effect != pm.effect:
                conflicts.append(
                    Conflict(
                        conflict_type=ConflictType.EFFECT_CONFLICT,
                        confidence=0.95,
                        explanation=(
                            f"Effect conflict: US/AC yêu cầu {ar.extracted.effect.value} "
                            f"nhưng Permission Matrix cấp {pm.effect.value}."
                        ),
                        evidence_us_ac=str(ar.extracted.effect.value),
                        evidence_pm=str(pm.effect.value),
                        related_entities=[ar.extracted],
                    )
                )

            us_scope = (ar.extracted.scope or "").lower()
            pm_scope = (pm.scope or "").lower()
            if us_scope and pm_scope and us_scope != pm_scope:
                scope_msg = (f"Scope conflict: US/AC yêu cầu scope '{ar.extracted.scope}' "
                             f"nhưng Permission Matrix cấp scope '{pm.scope}'.")
            elif not us_scope and pm_scope == "all" and self.scope_all_needs_mention:
                # đặc quyền tối thiểu: yêu cầu không xin "tất cả" mà PM cấp "all" → cấp dư quyền
                scope_msg = ("Scope conflict: US/AC không yêu cầu phạm vi toàn bộ nhưng Permission Matrix cấp "
                             "scope 'all' (cấp dư quyền so với nguyên tắc đặc quyền tối thiểu).")
            else:
                scope_msg = None
            if scope_msg:
                conflicts.append(
                    Conflict(
                        conflict_type=ConflictType.SCOPE_CONFLICT,
                        confidence=0.9 if us_scope else 0.75,
                        explanation=scope_msg,
                        evidence_us_ac=ar.extracted.scope,
                        evidence_pm=pm.scope,
                        related_entities=[ar.extracted],
                    )
                )

            us_cond = (ar.extracted.condition or "").strip()
            pm_cond = (pm.condition or "").strip()
            pm_has = not _is_trivial_condition(pm_cond)
            us_has = not _is_trivial_condition(us_cond)
            if pm_has and (not us_has or condition_similarity(us_cond, pm_cond) < self.cond_match):
                conflicts.append(
                    Conflict(
                        conflict_type=ConflictType.CONDITION_CONFLICT,
                        confidence=0.85,
                        explanation=(
                            f"Condition conflict: Permission Matrix yêu cầu điều kiện '{pm.condition}'"
                            + (
                                f" nhưng US/AC nêu '{ar.extracted.condition}'."
                                if ar.extracted.condition
                                else " nhưng US/AC không đề cập điều kiện này."
                            )
                        ),
                        evidence_us_ac=ar.extracted.condition,
                        evidence_pm=pm.condition,
                        related_entities=[ar.extracted],
                    )
                )
            elif us_has and not pm_has and self.cond_missing_in_pm:
                conflicts.append(
                    Conflict(
                        conflict_type=ConflictType.CONDITION_CONFLICT,
                        confidence=0.8,
                        explanation=(
                            f"Condition conflict: US/AC chỉ cho phép khi '{ar.extracted.condition}' "
                            f"nhưng Permission Matrix cấp quyền không kèm điều kiện."
                        ),
                        evidence_us_ac=ar.extracted.condition,
                        evidence_pm=None,
                        related_entities=[ar.extracted],
                    )
                )

            us_action = _normalize_action(ar.extracted.action)
            pm_action = _normalize_action(pm.action)
            if us_action and pm_action and us_action != pm_action:
                conflicts.append(
                    Conflict(
                        conflict_type=ConflictType.ACTION_CONFLICT,
                        confidence=0.88,
                        explanation=(
                            f"Action conflict: US/AC yêu cầu action '{ar.extracted.action}' "
                            f"nhưng PM cấp '{pm.action}'."
                        ),
                        evidence_us_ac=ar.extracted.action,
                        evidence_pm=pm.action,
                        related_entities=[ar.extracted],
                    )
                )

        if not conflicts:
            conflicts.append(
                Conflict(
                    conflict_type=ConflictType.NORMAL,
                    confidence=0.95,
                    explanation="Không phát hiện xung đột. Yêu cầu phân quyền nhất quán.",
                )
            )

        return conflicts