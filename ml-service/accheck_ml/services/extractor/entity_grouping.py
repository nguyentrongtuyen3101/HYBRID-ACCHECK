"""
Ghép các span BIO thành nhiều quyền (role, action, resource, effect, scope) cho 1 câu.

Câu requirement thường gộp nhiều quyền: "Nurses can view, edit and delete patient records but cannot export them".
Trước đây extractor chỉ trả span đầu tiên mỗi loại → chỉ kiểm được quyền "view". Module này tách mỗi ACTION thành
1 quyền, ghép với RESOURCE gần nhất phía sau (hoặc phía trước nếu không có), phủ định theo EFFECT đứng trước nó trong
cùng vế câu.

User story ("As a …, I want to …") theo quy ước chỉ nêu 1 nhu cầu → giữ 1 quyền (hành động đầu tiên).

Không phụ thuộc torch — dùng chung cho DeBERTaExtractor và build_expanded_dataset (dựng PM cho mẫu kiểm tra).
"""
from __future__ import annotations

import re

STORY_RE = re.compile(r"^\s*(?:as\s+an?\b|as\s+the\b)", re.IGNORECASE)
_PURPOSE = re.compile(r",?\s+(?:so\s+that|so\s+i|in\s+order\s+to)\b", re.IGNORECASE)
_CLAUSE_BREAK = re.compile(r"\b(?:but|while|whereas|however|although|except)\b|[;.]", re.IGNORECASE)
_DENY_CUE = re.compile(r"\b(?:cannot|can\s*not|can't|must\s+not|mustn't|should\s+not|shouldn't|may\s+not|"
                       r"(?:is|are)\s+not\s+(?:allowed|permitted|authori[sz]ed)\s+to|never|not\s+be\s+able\s+to)\b",
                       re.IGNORECASE)
MAX_PERMISSIONS = 4
MAX_ENTITIES = 8  # sau khi nhân theo các vai trò nối nhau
# "Farm managers and assistant farm managers", "An LHCP, patient and representative": giữa hai ROLE chỉ có liên từ
_ROLE_COORD = re.compile(r"\s*(?:,|,?\s*\b(?:and|or|and/or)\b|&)\s*(?:(?:the|an?)\s+)?", re.IGNORECASE)

Span = tuple[int, int, str]  # (start, end, type)


def is_story(text: str) -> bool:
    return bool(STORY_RE.match(text))


def coordinated_roles(text: str, roles: list[Span], role: Span | None) -> list[Span]:
    """Vai trò `role` cùng các ROLE đứng liền trước nó, nối bằng and/or/dấu phẩy (cùng là chủ thể của hành động)."""
    if role is None:
        return []
    i, group = roles.index(role), [role]
    while i > 0 and _ROLE_COORD.fullmatch(text[roles[i - 1][1]:roles[i][0]]):
        i -= 1
        group.insert(0, roles[i])
    return group


def group_permissions(text: str, spans: list[Span]) -> list[dict]:
    """Trả danh sách quyền: {"action", "resource", "scope", "role": (s, e) | None, "roles": [(s, e), …],
    "deny": bool | None}. "roles" gồm cả các vai trò nối nhau ("X and Y can …"); "role" là vai trò gần hành động nhất.
    deny=None nghĩa là câu không có span EFFECT nào (để extractor tự đoán theo từ khóa)."""
    main_end = (m.start() if (m := _PURPOSE.search(text)) else len(text))
    spans = sorted(sp for sp in spans if sp[0] < main_end)
    actions = [sp for sp in spans if sp[2] == "ACTION"]
    resources = [sp for sp in spans if sp[2] == "RESOURCE"]
    effects = [sp for sp in spans if sp[2] == "EFFECT"]
    scopes = [sp for sp in spans if sp[2] == "SCOPE"]
    roles = [sp for sp in spans if sp[2] == "ROLE"]
    if not actions:
        return []
    if is_story(text):
        actions = actions[:1]

    out, seen = [], set()
    for a in actions:
        res = next((r for r in resources if r[0] >= a[1]), None) or next(
            (r for r in reversed(resources) if r[1] <= a[0]), None)
        if effects:
            prev = [e for e in effects if e[1] <= a[0]]
            deny = bool(prev) and not _CLAUSE_BREAK.search(text[prev[-1][1]: a[0]])
        else:
            deny = None
        lo, hi = a[0], (res[1] if res and res[0] >= a[0] else a[1])
        scope = next((s for s in scopes if lo <= s[0] < hi), None)
        if scope is None and len(actions) == 1 and scopes:
            scope = scopes[0]
        key = (text[a[0]:a[1]].lower(), text[res[0]:res[1]].lower() if res else None)
        if key in seen:
            continue
        seen.add(key)
        # vai trò: ROLE gần nhất đứng trước hành động ("Managers can approve…, while employees can submit…")
        role = next((r for r in reversed(roles) if r[1] <= a[0]), roles[0] if roles else None)
        out.append({"action": a[:2], "resource": res[:2] if res else None, "deny": deny,
                    "scope": scope[:2] if scope else None, "role": role[:2] if role else None,
                    "roles": [r[:2] for r in coordinated_roles(text, roles, role)]})
        if len(out) == MAX_PERMISSIONS:
            break
    return out


def trim_at_clause_break(text: str, spans: list[Span]) -> list[Span]:
    """Cắt span RESOURCE/ROLE tại chỗ ngắt vế: model đôi khi gộp "records but cannot export them" vào tài nguyên."""
    out = []
    for s, e, t in spans:
        if t in ("RESOURCE", "ROLE") and (m := _CLAUSE_BREAK.search(text, s, e)) and m.start() > s:
            e = len(text[:m.start()].rstrip(" ,"))
        out.append((s, e, t))
    return out


def cue_deny(text: str, action_start: int) -> bool:
    """Khi model không gắn EFFECT: quyền bị phủ định nếu có từ phủ định đứng trước hành động trong cùng vế câu."""
    cues = [m for m in _DENY_CUE.finditer(text, 0, action_start)]
    return bool(cues) and not _CLAUSE_BREAK.search(text[cues[-1].end(): action_start])


def expand_roles(text: str, groups: list[dict]) -> list[dict]:
    """Nhân mỗi quyền theo từng vai trò trong "roles" (bỏ trùng theo chữ), tối đa MAX_ENTITIES."""
    out, seen = [], set()
    for g in groups:
        for r in g.get("roles") or [g["role"]]:
            key = (text[r[0]:r[1]].lower() if r else None, g["action"], g["resource"])
            if key in seen:
                continue
            seen.add(key)
            out.append({**g, "role": r})
    return out[:MAX_ENTITIES]



# Model đôi khi mở span RESOURCE mới giữa một cụm danh từ: "view a [previously created] [lab procedure]",
# "view all [my] [posted bed spaces]", "edit an [existing] [user's information]" → bộ ghép chỉ lấy mảnh đầu.
# Hai mảnh RESOURCE chỉ cách nhau khoảng trắng là một cụm → gộp; bỏ liên từ thừa ở cuối ("information and").
_TRAIL_CONJ = re.compile(r"(?:\s+(?:and|or))+$", re.IGNORECASE)


def merge_adjacent_resources(text: str, spans: list[Span]) -> list[Span]:
    out: list[Span] = []
    for s, e, t in sorted(spans):
        if t == "RESOURCE" and (m := _TRAIL_CONJ.search(text, s, e)) and m.start() > s:
            e = m.start()
        if t == "RESOURCE" and out and out[-1][2] == "RESOURCE" and not text[out[-1][1]:s].strip():
            out[-1] = (out[-1][0], e, t)
        else:
            out.append((s, e, t))
    return out
