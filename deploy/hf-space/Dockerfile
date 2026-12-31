# Image ML cho Hugging Face Space (Docker SDK). Build context là thư mục do build.sh dựng ra,
# chỉ chứa code accheck_ml + đúng 1 checkpoint DeBERTa + cache SBERT (không kéo gì từ mạng khi chạy).
FROM python:3.12-slim

# HF chạy container bằng user uid 1000
RUN useradd -m -u 1000 user
WORKDIR /srv

COPY requirements.txt .
RUN pip install --no-cache-dir --upgrade pip \
    && pip install --no-cache-dir torch --index-url https://download.pytorch.org/whl/cpu \
    && pip install --no-cache-dir -r requirements.txt

COPY pyproject.toml .
COPY accheck_ml ./accheck_ml
RUN pip install --no-cache-dir --no-deps .

COPY --chown=1000:1000 models /srv/data/models
RUN mkdir -p /srv/.cache/huggingface && chown -R 1000:1000 /srv/.cache

ENV HF_HOME=/srv/.cache/huggingface \
    MODEL_CACHE_DIR=/srv/data/models \
    DEBERTA_MODEL_DIR=/srv/data/models/deberta-extractor \
    HF_HUB_OFFLINE=1 \
    OMP_NUM_THREADS=2 \
    MKL_NUM_THREADS=2 \
    PORT=7860

USER user
EXPOSE 7860
CMD ["accheck-ml-serve"]
