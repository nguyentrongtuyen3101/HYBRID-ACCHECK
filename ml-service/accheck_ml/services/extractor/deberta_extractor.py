"""
Requirement Extractor dùng DeBERTa Token Classification (fine-tuned).
Load checkpoint từ DEBERTA_MODEL_DIR (mặc định data/models/deberta-extractor/)
Theo đúng thiết kế đề tài: DeBERTa Token Classification.
"""
from __future__ import annotations

import json
import re
from pathlib import Path

import torch
from loguru import logger
from transformers import AutoModelForTokenClassification, AutoTokenizer

from accheck_ml.domain.enums.conflict import ArtifactSource, EffectType
from accheck_ml.domain.entities.access_control import ExtractedEntity
from accheck_ml.services.extractor.base import BaseExtractor
from accheck_ml.services.extractor.entity_grouping import Span, cue_deny, expand_roles, merge_adjacent_resources, group_permissions, trim_at_clause_break
from accheck_ml.services.extractor.condition_fix import fix_conditions
from accheck_ml.training.normalize_spans import split_verb_in_resource

DEFAULT_MODEL_DIR = "data/models/deberta-extractor"
_PURPOSE = re.compile(r",?\s+(?:so\s+that|so\s+i|in\s+order\s+to)\b", re.IGNORECASE)


class DeBERTaExtractor(BaseExtractor):
    def __init__(self, model_dir: str | None = None, device: str | None = None):
        self.model_dir = Path(model_dir or DEFAULT_MODEL_DIR)
        self.device = device or ("cuda" if torch.cuda.is_available() else "cpu")
        self._model = None
        self._tokenizer = None
        self._id2label: dict[int, str] = {}
        self._loaded = False

    def load_model(self) -> None:
        if self._loaded:
            return
        if not self.model_dir.exists():
            raise FileNotFoundError(
                f"Checkpoint không tồn tại: {self.model_dir}. "
                "Chạy accheck-ml-train trước."
            )
        logger.info(f"[DeBERTaExtractor] Loading from {self.model_dir} → {self.device}")
        self._tokenizer = AutoTokenizer.from_pretrained(str(self.model_dir))
        self._model = AutoModelForTokenClassification.from_pretrained(str(self.model_dir))
        self._model.to(self.device)
        self._model.eval()

        label_maps_path = self.model_dir / "label_maps.json"
        if label_maps_path.exists():
            with open(label_maps_path, encoding="utf-8") as f:
                maps = json.load(f)
            self._id2label = {int(k): v for k, v in maps["id2label"].items()}
        else:
            self._id2label = {int(k): v for k, v in self._model.config.id2label.items()}
        self._loaded = True
        logger.info(f"[DeBERTaExtractor] Ready. Labels: {list(self._id2label.values())}")

    async def extract(self, text: str, source: str = "User Story") -> list[ExtractedEntity]:
        if not text or not text.strip():
            return []
        if not self._loaded:
            self.load_model()

        logger.info(f"[DeBERTaExtractor] Extracting: {text[:80]}...")
        encoded = self._tokenizer(
            text,
            return_tensors="pt",
            truncation=True,
            max_length=128,
            return_offsets_mapping=True,
        )
        offset_mapping = encoded.pop("offset_mapping")[0].tolist()
        encoded = {k: v.to(self.device) for k, v in encoded.items()}

        with torch.no_grad():
            outputs = self._model(**encoded)
            predictions = outputs.logits.argmax(dim=-1)[0].cpu().tolist()

        spans = self._bio_to_spans(text, predictions, offset_mapping)
        entities = self._spans_to_entities(spans, text, source)
        if not entities:
            logger.warning("[DeBERTaExtractor] Không trích được entity nào")
        return entities

    def _bio_to_spans(
        self,
        text: str,
        pred_ids: list[int],
        offset_mapping: list[tuple[int, int]],
    ) -> list[Span]:
        # Ghép span theo vị trí ký tự trong câu gốc (không nối các mảnh subword bằng dấu cách,
        # vd. "rec"+"ords" phải ra "records" chứ không phải "rec ords"). Trả (start, end, type).
        spans: list[Span] = []
        cur_type: str | None = None
        cur_start = cur_end = 0

        def flush():
            nonlocal cur_type
            if cur_type:
                raw = text[cur_start:cur_end]
                s = cur_start + (len(raw) - len(raw.lstrip(" ,.;:")))
                e = cur_start + len(raw.rstrip(" ,.;:"))
                if e > s:
                    spans.append((s, e, cur_type))
            cur_type = None

        for pred_id, (start, end) in zip(pred_ids, offset_mapping):
            if start == end:
                continue
            label = self._id2label.get(pred_id, "O")
            tag = label[2:] if label[:2] in ("B-", "I-") else None
            if tag is None:
                flush()
            elif label.startswith("B-") or tag != cur_type:
                flush()
                cur_type, cur_start, cur_end = tag, start, end
            else:
                cur_end = end
        flush()
        return fix_conditions(text, merge_adjacent_resources(text, split_verb_in_resource(text, trim_at_clause_break(text, spans))))

    @staticmethod
    def _clean_scope(scope: str | None) -> str | None:
        if not scope:
            return None
        scope_l = scope.lower()
        if "assigned" in scope_l:
            return "assigned"
        if "own" in scope_l or "my" in scope_l:
            return "own"
        if "all" in scope_l:
            return "all"
        return scope_l.split()[0]

    def _spans_to_entities(self, spans: list[Span], text: str, source: str) -> list[ExtractedEntity]:
        """Mỗi quyền (ACTION + RESOURCE) thành 1 entity; role/điều kiện dùng chung cả câu.
        User story giữ 1 quyền; câu requirement có thể ra nhiều quyền (xem entity_grouping)."""
        if not spans:
            return []
        sub = lambda sp: text[sp[0]:sp[1]] if sp else None  # noqa: E731
        first = lambda t: next((sp for sp in spans if sp[2] == t), None)  # noqa: E731

        conds = [sub(sp) for sp in spans if sp[2] == "CONDITION"]
        condition = "; ".join(conds) if conds else None
        artifact = (
            ArtifactSource(source)
            if source in ArtifactSource._value2member_map_
            else ArtifactSource.USER_STORY
        )

        groups = expand_roles(text, group_permissions(text, spans))
        if not groups:
            # Không có ACTION: vẫn trả 1 entity (role/resource) để aligner báo thiếu thông tin
            res, sc = first("RESOURCE"), first("SCOPE")
            ro = first("ROLE")
            groups = [{"action": None, "resource": res[:2] if res else None, "deny": None,
                       "scope": sc[:2] if sc else None, "role": ro[:2] if ro else None}]

        out: list[ExtractedEntity] = []
        main = _PURPOSE.split(text, 1)[0]
        for g in groups:
            role = sub(g["role"])
            role = role.strip().title() if role else None
            action = sub(g["action"])
            action = action.lower().strip().split()[0] if action and action.strip() else None
            resource = sub(g["resource"])
            if resource:
                words = [w for w in resource.split()
                         if w.lower() not in ("assigned", "own", "all", "my", "their", "the", "a", "an")]
                resource = " ".join(words or resource.split()).title()
            scope = self._clean_scope(sub(g["scope"]))
            if not scope and g["resource"]:
                # "edit my library fields" — sở hữu cách "my/our" trước tài nguyên (trong mệnh đề chính) = phạm vi own
                head = re.escape(sub(g["resource"]).split()[0])
                if re.search(r"\b(?:my|our)\s+(?:[\w\"'’-]+\s+){0,2}?" + head, main, re.IGNORECASE):
                    scope = "own"
            deny = g["deny"] if g["deny"] is not None else bool(g["action"] and cue_deny(text, g["action"][0]))
            out.append(ExtractedEntity(
                role=role,
                action=action,
                resource=resource,
                effect=EffectType.DENY if deny else EffectType.ALLOW,
                condition=condition,
                scope=scope,
                source=artifact,
                confidence=0.75 if (role and action and resource) else 0.5,
            ))
        return out
