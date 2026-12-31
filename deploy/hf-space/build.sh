#!/usr/bin/env bash
# Dựng thư mục upload cho Hugging Face Space rồi (tuỳ chọn) đẩy lên.
#   ./build.sh                      -> chỉ dựng, in ra đường dẫn thư mục
#   ./build.sh <user>/<space-name>  -> dựng + tạo Space private (nếu chưa có) + upload
# Cần đã chạy `hf auth login` (token quyền write) trước khi upload.
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
ML="$HERE/../../ml-service"
CKPT="${CKPT:-deberta-extractor}"
SBERT="models--sentence-transformers--all-MiniLM-L6-v2"

STAGE="$(mktemp -d "${TMPDIR:-/tmp}/reqsentinel-hf-XXXXXX")"
cp "$HERE/Dockerfile" "$HERE/README.md" "$ML/requirements.txt" "$ML/pyproject.toml" "$STAGE/"
rsync -a --exclude '__pycache__' "$ML/accheck_ml" "$STAGE/"

mkdir -p "$STAGE/models/deberta-extractor"
for f in config.json label_maps.json model.safetensors tokenizer.json tokenizer_config.json \
         special_tokens_map.json spm.model added_tokens.json; do
  [ -f "$ML/data/models/$CKPT/$f" ] && cp -p "$ML/data/models/$CKPT/$f" "$STAGE/models/deberta-extractor/"
done
# Cache SBERT: chép theo dạng file thật (bỏ symlink sang blobs/) để chạy offline
mkdir -p "$STAGE/models/$SBERT"
cp -rL "$ML/data/models/$SBERT/snapshots" "$ML/data/models/$SBERT/refs" "$STAGE/models/$SBERT/"

du -sh "$STAGE"
echo "STAGE=$STAGE"

[ $# -ge 1 ] || exit 0
SPACE="$1"
command -v hf >/dev/null || { echo "Chưa có lệnh 'hf' (pip install -U huggingface_hub)"; exit 1; }
hf repo create "$SPACE" --repo-type space --space-sdk docker --private --exist-ok
hf upload "$SPACE" "$STAGE" . --repo-type space --commit-message "Deploy ML service"
echo "Đã đẩy lên https://huggingface.co/spaces/$SPACE"
