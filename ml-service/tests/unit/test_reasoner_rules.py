"""Luật so khớp / suy luận thêm ở đợt mở rộng dữ liệu (DU-LIEU-HUAN-LUYEN.md mục 10.6) — không cần model."""
import asyncio

from accheck_ml.domain.entities.access_control import ExtractedEntity, PermissionMatrixEntry
from accheck_ml.domain.enums.conflict import ArtifactSource, ConflictType, EffectType
from accheck_ml.services.acrg.graph import AccessControlRequirementGraph
from accheck_ml.services.aligner.base import AlignmentResult
from accheck_ml.services.aligner.weighted_aligner import qualifier_mismatch
from accheck_ml.services.reasoner.symbolic_reasoner import SymbolicReasoner, condition_similarity


def _detect(entity: ExtractedEntity, pm: PermissionMatrixEntry | None) -> list[str]:
    ar = AlignmentResult(extracted=entity, matched_pm_row=pm, similarity_score=1.0 if pm else 0.0,
                         is_matched=pm is not None)
    out = asyncio.run(SymbolicReasoner().detect([ar], AccessControlRequirementGraph()))
    return [c.conflict_type.value for c in out]


def _ent(**kw) -> ExtractedEntity:
    base = {"role": "Vendor", "action": "view", "resource": "Commission Report", "effect": EffectType.ALLOW}
    return ExtractedEntity(**{**base, **kw})


def _pm(**kw) -> PermissionMatrixEntry:
    base = {"role": "Vendor", "action": "view", "resource": "Commission Report", "effect": EffectType.ALLOW}
    return PermissionMatrixEntry(**{**base, **kw})


def test_condition_similarity_tolerates_span_boundaries():
    assert condition_similarity("during business hours", "business hours") == 1.0
    assert condition_similarity("only when the patient confirms the change", "patient confirms change") == 1.0
    assert condition_similarity("during business hours", "requires manager approval") == 0.0


def test_qualifier_marks_different_role():
    assert qualifier_mismatch("Order Manager", "Senior Order Manager")
    assert qualifier_mismatch("Logged In B2B User", "B2B Read-Only User")
    assert not qualifier_mismatch("Order Managers", "Order Manager")
    assert not qualifier_mismatch("Senior Order Manager", "Order Manager")  # chỉ xét từ PM có thêm


def test_condition_in_requirement_but_not_in_pm_is_conflict():
    assert _detect(_ent(condition="during business hours"), _pm()) == [ConflictType.CONDITION_CONFLICT.value]


def test_equivalent_condition_is_normal():
    assert _detect(_ent(condition="during business hours"), _pm(condition="Business hours")) == ["Normal"]


def test_pm_all_scope_without_mention_is_scope_conflict():
    assert _detect(_ent(scope=None), _pm(scope="all")) == [ConflictType.SCOPE_CONFLICT.value]
    assert _detect(_ent(scope="all"), _pm(scope="all")) == ["Normal"]
    assert _detect(_ent(scope=None), _pm(scope="own")) == ["Normal"]


def test_unmatched_acceptance_criteria_entity_is_not_missing():
    ac = _ent(source=ArtifactSource.ACCEPTANCE_CRITERIA, resource="Error Message")
    assert _detect(ac, None) == ["Normal"]
    assert _detect(_ent(), None) == [ConflictType.MISSING_PERMISSION.value]


def test_condition_similarity_opposite_and_numbers():
    from accheck_ml.services.reasoner.symbolic_reasoner import condition_similarity
    assert condition_similarity("outside business hours", "Only during business hours") == 0.0
    assert condition_similarity("before the page goes live", "Only after the page is published") == 0.0
    assert condition_similarity("within 30 days of delivery", "Within 14 days of delivery") == 0.0
    assert condition_similarity("during business hours", "Only during business hours") == 1.0
    assert condition_similarity("within 30 days", "within 30 days of delivery") == 1.0


def test_entity_grouping_multi_permission():
    from accheck_ml.services.extractor.entity_grouping import cue_deny, group_permissions, trim_at_clause_break
    t = "Nurses can view and edit patient records but cannot export them."
    sp = [(0, 6, "ROLE"), (11, 15, "ACTION"), (20, 24, "ACTION"), (25, 61, "RESOURCE")]
    sp = trim_at_clause_break(t, sp)
    assert t[sp[-1][0]:sp[-1][1]] == "patient records"
    g = group_permissions(t, sp)
    assert [t[slice(*x["action"])] for x in g] == ["view", "edit"]
    assert all(t[slice(*x["resource"])] == "patient records" for x in g)
    assert not cue_deny(t, 11) and cue_deny("Guests cannot edit or delete posts", 19)
    story = "As a customer, I want to view and download my invoices so that I can pay."
    assert len(group_permissions(story, [(5, 13, "ROLE"), (25, 29, "ACTION"), (34, 42, "ACTION"), (43, 54, "RESOURCE")])) == 1


def test_normalize_spans_convention():
    from accheck_ml.training.normalize_spans import normalize_spans
    t = "A system administrator can add, edit, and delete domains from the system."
    out = normalize_spans(t, [(2, 22, "ROLE"), (27, 30, "ACTION"), (32, 36, "RESOURCE")])
    assert [t[s:e] for s, e, k in out if k == "ACTION"] == ["add", "edit", "delete"]
    assert [t[s:e] for s, e, k in out if k == "RESOURCE"] == ["domains"]
    assert normalize_spans(t, out) == out  # idempotent
    t = "Technicians can update inventories only during working hours."
    i = t.find("during")
    out = normalize_spans(t, [(0, 11, "ROLE"), (16, 22, "ACTION"), (23, 34, "RESOURCE"), (i, len(t) - 1, "CONDITION")])
    assert [t[s:e] for s, e, k in out if k == "CONDITION"] == ["only during working hours"]


class _OneHotNormalizer:
    """Embedding one-hot theo từ: cùng chuỗi → giống 1, khác chuỗi → 0 (đủ để thử logic aligner)."""
    vocab: dict[str, int] = {}

    def _vec(self, text: str) -> list[float]:
        i = self.vocab.setdefault(text.lower(), len(self.vocab))
        return [1.0 if j == i else 0.0 for j in range(32)]

    async def embed_text(self, text: str) -> list[float]:
        return self._vec(text)

    cosine_similarity = staticmethod(__import__(
        "accheck_ml.services.normalizer.base", fromlist=["BaseNormalizer"]).BaseNormalizer.cosine_similarity)


def test_action_granted_to_other_role_is_missing_not_action_conflict():
    from accheck_ml.services.aligner.weighted_aligner import WeightedAligner
    from accheck_ml.services.normalizer.base import NormalizedEntity

    norm = _OneHotNormalizer()
    e = _ent(role="HR Manager", action="remove", resource="Employee Details")
    ne = NormalizedEntity(original=e, normalized_role=e.role, normalized_action=e.action,
                          normalized_resource=e.resource, role_embedding=norm._vec(e.role),
                          action_embedding=norm._vec(e.action), resource_embedding=norm._vec(e.resource))
    pm = [_pm(role="HR Manager", action="change", resource="Employee Details"),
          _pm(role="IT Staff", action="remove", resource="Employee Details")]
    al = WeightedAligner(norm)
    [ar] = asyncio.run(al.align([ne], pm))
    assert not ar.is_matched  # PM cấp "remove" cho vai trò khác → thiếu quyền, không phải đổi hành động
    [ar2] = asyncio.run(al.align([ne], pm[:1]))
    assert ar2.is_matched and ar2.matched_pm_row.action == "change"  # không có dòng vai trò khác → vẫn Action Conflict


def test_condition_fix_boundaries():
    from accheck_ml.services.extractor.condition_fix import fix_conditions

    def cond(text, part):
        s = text.index(part)
        return [text[a:b] for a, b, t in fix_conditions(text, [(s, s + len(part), "CONDITION")]) if t == "CONDITION"]

    t = "Staff can update data during normal working hours for daily reporting."
    assert cond(t, "during normal working hours for daily") == ["during normal working hours"]
    t = "Tellers can modify records only if they have received approval from the manager."
    assert cond(t, "only if they") == ["only if they have received approval from the manager"]
    t = "Technicians may delete records provided they have received explicit consent."
    assert cond(t, "received explicit consent") == ["provided they have received explicit consent"]


def test_missing_row_not_borrowed_from_other_action():
    from accheck_ml.services.aligner.weighted_aligner import WeightedAligner
    from accheck_ml.services.normalizer.base import NormalizedEntity

    norm = _OneHotNormalizer()

    def ne(action):
        e = _ent(role="School Admin", action=action, resource="Academic Record")
        return NormalizedEntity(original=e, normalized_role=e.role, normalized_action=action,
                                normalized_resource=e.resource, role_embedding=norm._vec(e.role),
                                action_embedding=norm._vec(action), resource_embedding=norm._vec(e.resource))
    pm = [_pm(role="School Admin", action="access", resource="Academic Record"),
          _pm(role="School Admin", action="delete", resource="Academic Record")]
    res = asyncio.run(WeightedAligner(norm).align([ne("access"), ne("modify"), ne("delete")], pm))
    assert [r.is_matched for r in res] == [True, False, True]  # PM thiếu dòng "modify" → Missing, không mượn dòng khác


def test_split_verb_in_resource():
    from accheck_ml.training.normalize_spans import split_verb_in_resource

    t = "The user can read data and modify the schema."
    s = t.index("data")
    out = [(t[a:b], ty) for a, b, ty in split_verb_in_resource(t, [(s, t.index("."), "RESOURCE")])]
    assert out == [("data", "RESOURCE"), ("modify", "ACTION"), ("schema", "RESOURCE")]
    t = "Staff can view hardware and software resources."
    s = t.index("hardware")
    assert split_verb_in_resource(t, [(s, t.index("."), "RESOURCE")]) == [(s, t.index("."), "RESOURCE")]


def test_coordinated_roles_expand_to_each_subject():
    from accheck_ml.services.extractor.entity_grouping import expand_roles, group_permissions

    def perms(t, parts):
        spans, pos = [], 0
        for w, ty in parts:
            s = t.index(w, pos)
            spans.append((s, s + len(w), ty))
            pos = s + len(w)
        return [(t[slice(*g["role"])], t[slice(*g["action"])]) for g in expand_roles(t, group_permissions(t, spans))]

    t = "Farm managers and assistant farm managers can access and delete crop reports."
    assert perms(t, [("Farm managers", "ROLE"), ("assistant farm managers", "ROLE"), ("access", "ACTION"),
                     ("delete", "ACTION"), ("crop reports", "RESOURCE")]) == [
        ("Farm managers", "access"), ("assistant farm managers", "access"),
        ("Farm managers", "delete"), ("assistant farm managers", "delete")]
    t = "Doctors can view records and nurses can edit charts."  # hai vế riêng → không nhân vai trò
    assert perms(t, [("Doctors", "ROLE"), ("view", "ACTION"), ("records", "RESOURCE"), ("nurses", "ROLE"),
                     ("edit", "ACTION"), ("charts", "RESOURCE")]) == [("Doctors", "view"), ("nurses", "edit")]


def test_row_of_co_subject_is_not_wrong_subject():
    from accheck_ml.services.aligner.weighted_aligner import WeightedAligner
    from accheck_ml.services.normalizer.base import NormalizedEntity

    norm = _OneHotNormalizer()

    def ne(role):
        e = _ent(role=role, action="modify", resource="Harvest Data")
        return NormalizedEntity(original=e, normalized_role=role, normalized_action="modify",
                                normalized_resource=e.resource, role_embedding=norm._vec(role),
                                action_embedding=norm._vec("modify"), resource_embedding=norm._vec(e.resource))
    pm = [_pm(role="Farm Manager", action="uninstall", resource="Harvest Data"),
          _pm(role="Senior Agronomist", action="modify", resource="Harvest Data")]
    res = asyncio.run(WeightedAligner(norm).align([ne("Farm Manager"), ne("Senior Agronomist")], pm))
    # "Senior Agronomist" cũng là chủ thể của câu → dòng của họ không biến lỗi đổi hành động thành thiếu quyền
    assert res[0].is_matched and res[0].matched_pm_row.action == "uninstall"
