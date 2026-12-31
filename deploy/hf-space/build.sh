#!/usr/bin/env bash
# Dựng thư mục upload cho Hugging Face Space rồi (tuỳ chọn) đẩy lên.
#   ./build.sh                      -> chỉ dựng, in ra đường dẫn thư mục
#   ./build.sh [<user>/]<space-name> -> dựng + tạo Space private (nếu chưa có) + upload
#                                     (bỏ <user>/ thì lấy tài khoản của token)
# Cần token quyền write: `hf auth login`, hoặc không có lệnh hf thì
#   read -rs HF_TOKEN && export HF_TOKEN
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
if command -v hf >/dev/null; then
  hf repos create "$SPACE" --repo-type space --space-sdk docker --flavor cpu-basic --private --exist-ok
  hf upload "$SPACE" "$STAGE" . --repo-type space --commit-message "Deploy ML service"
else
  # Không có lệnh hf: chạy trong container (token lấy từ biến HF_TOKEN, không ghi ra đĩa)
  [ -n "${HF_TOKEN:-}" ] || { echo "Đặt HF_TOKEN (token Write) trước: read -rs HF_TOKEN && export HF_TOKEN"; exit 1; }
  docker run --rm -e HF_TOKEN -e SPACE="$SPACE" -v "$STAGE":/stage:ro python:3.12-slim sh -c '
    pip install -q --root-user-action=ignore huggingface_hub &&
    case "$SPACE" in */*) ;; *) SPACE="$(python -c "from huggingface_hub import whoami; print(whoami()[\"name\"])")/$SPACE" ;; esac &&
    echo "Space: $SPACE" &&
    hf repos create "$SPACE" --repo-type space --space-sdk docker --flavor cpu-basic --private --exist-ok &&
    hf upload "$SPACE" /stage . --repo-type space --commit-message "Deploy ML service"'
fi
rm -rf "$STAGE"
echo "Đã đẩy xong. Trang Space: https://huggingface.co/spaces/<user>/${SPACE##*/}"
echo "Địa chỉ cho ML_SERVICE_URL: https://<user>-${SPACE##*/}.hf.space (user viết thường, dấu . _ thành -)"
