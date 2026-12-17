from functools import lru_cache
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    model_config = SettingsConfigDict(
        env_file=".env",
        env_file_encoding="utf-8",
        case_sensitive=False,
        extra="ignore",
    )

    APP_NAME: str = "ReqSentinel ML Service"
    APP_VERSION: str = "0.2.0"

    # Token nội bộ: API service (Go) gửi qua header X-Internal-Token.
    # Để trống = không kiểm tra (chỉ nên dùng khi chạy local).
    INTERNAL_TOKEN: str = ""
    # Load model ngay khi start để request đầu tiên không bị cold-start.
    WARMUP_ON_STARTUP: bool = True
    # Ghi đè nhãn phiên bản model (để trống = tự sinh từ extractor + checkpoint + SBERT)
    MODEL_VERSION: str = ""

    DEBERTA_MODEL_NAME: str = "microsoft/deberta-v3-base"
    DEBERTA_MODEL_DIR: str = "data/models/deberta-extractor"
    SBERT_MODEL_NAME: str = "sentence-transformers/all-MiniLM-L6-v2"
    MODEL_CACHE_DIR: str = "data/models"

    ALIGNMENT_THRESHOLD: float = 0.45
    ROLE_WEIGHT: float = 0.35
    ACTION_WEIGHT: float = 0.35
    RESOURCE_WEIGHT: float = 0.30
    # Ngưỡng tối thiểu từng thành phần: dòng PM khác hẳn vai trò / tài nguyên thì không được coi là khớp,
    # dù tổng điểm có trọng số vượt ALIGNMENT_THRESHOLD (nếu không, Missing Permission bị đoán thành Normal).
    ROLE_MIN_SIM: float = 0.6
    RESOURCE_MIN_SIM: float = 0.4
    # PM cấp hành động giống >= mức này cho vai trò khác (dòng cùng vai trò là hành động khác) → lỗi chủ thể = Missing
    ACTION_SAME_SIM: float = 0.85
    # Hai điều kiện coi là một nếu tỉ lệ từ nội dung trùng nhau (overlap coefficient) >= ngưỡng này
    CONDITION_MATCH_SIM: float = 0.5
    # Câu yêu cầu có điều kiện (không tầm thường) mà PM cấp quyền vô điều kiện → Condition Conflict
    CONDITION_MISSING_IN_PM: bool = True
    # Thực thể trích từ Acceptance Criteria không khớp dòng PM nào có bị báo Missing Permission không
    MISSING_FROM_AC: bool = False
    # Yêu cầu không nêu phạm vi mà PM cấp scope "all" → Scope Conflict (đặc quyền tối thiểu)
    SCOPE_ALL_REQUIRES_MENTION: bool = True

    LOG_LEVEL: str = "INFO"


@lru_cache
def get_settings() -> Settings:
    return Settings()
