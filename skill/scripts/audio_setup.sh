#!/usr/bin/env bash
set -euo pipefail

BASE_DIR="$HOME/.memova-lan"
VENV_DIR="$BASE_DIR/audio-venv"
VENV_PY="$VENV_DIR/bin/python"
MODELS_DIR="$BASE_DIR/models"

CMD="${1:-check}"
shift || true

MODEL_SOURCE=""
WITH_MLX_WHISPER=false
while [[ $# -gt 0 ]]; do
  case "$1" in
    --model-source)
      MODEL_SOURCE="${2:-}"
      shift 2
      ;;
    --with-mlx-whisper)
      WITH_MLX_WHISPER=true
      shift
      ;;
    *)
      printf '{"ok":false,"error":"unknown option: %s"}\n' "$1" >&2
      exit 2
      ;;
  esac
done

pick_python() {
  for cand in /opt/homebrew/bin/python3.13 /opt/homebrew/bin/python3.12 /opt/homebrew/bin/python3.11 python3.13 python3.12 python3.11 python3; do
    if command -v "$cand" >/dev/null 2>&1; then
      local p
      p="$(command -v "$cand")"
      if "$p" -c 'import sys; sys.exit(0 if (3,10) <= sys.version_info[:2] < (3,14) else 1)' >/dev/null 2>&1; then
        printf '%s\n' "$p"
        return 0
      fi
    fi
  done
  return 1
}

sha256_ok() {
  local path="$1" expected="$2"
  [[ -f "$path" ]] || return 1
  local actual
  actual="$(shasum -a 256 "$path" | awk '{print $1}')"
  [[ "$actual" == "$expected" ]]
}

MODEL_SPECS=(
  "sensevoice-small-int8/model.int8.onnx|c71f0ce00bec95b07744e116345e33d8cbbe08cef896382cf907bf4b51a2cd51|https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/resolve/2365baeacb507f821a0c8120fcee3d484dba7a07/model.int8.onnx?download=true"
  "sensevoice-small-int8/tokens.txt|f449eb28dc567533d7fa59be34e2abca8784f771850c78a47fb731a31429a1dc|https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/resolve/2365baeacb507f821a0c8120fcee3d484dba7a07/tokens.txt?download=true"
  "sensevoice-small-int8/silero_vad.onnx|9e2449e1087496d8d4caba907f23e0bd3f78d91fa552479bb9c23ac09cbb1fd6|https://huggingface.co/R4kSo1997/sherpa-onnx-silero-vad-v5/resolve/4a6e5a75370a3ca741c950f8feda0dbed11c18ac/silero_vad.onnx?download=true"
  "pyannote-3-fp32-campplus-zh-en-v1/segmentation.onnx|220ad67ca923bef2fa91f2390c786097bf305bceb5e261d4af67b38e938e1079|https://huggingface.co/csukuangfj/sherpa-onnx-pyannote-segmentation-3-0/resolve/9403a6902bb58e3d5ae8c7e77c3422de279db2e0/model.onnx?download=true"
  "pyannote-3-fp32-campplus-zh-en-v1/embedding.onnx|aa3cfc16963a10586a9393f5035d6d6b57e98d358b347f80c2a30bf4f00ceba2|https://huggingface.co/csukuangfj/speaker-embedding-models/resolve/0743f301363dec56491a490f6d6cbc9d67f9a3bf/3dspeaker_speech_campplus_sv_zh_en_16k-common_advanced.onnx?download=true"
)

emit_check() {
  local ffmpeg_ready=false venv_ready=false sv_ready=false diar_ready=false mlx_ready=false
  command -v ffmpeg >/dev/null 2>&1 && ffmpeg_ready=true
  if [[ -x "$VENV_PY" ]] && "$VENV_PY" -c "import sherpa_onnx, numpy" >/dev/null 2>&1; then
    venv_ready=true
  fi
  if [[ -x "$VENV_PY" ]] && "$VENV_PY" -c "import mlx_whisper" >/dev/null 2>&1; then
    mlx_ready=true
  fi
  if sha256_ok "$MODELS_DIR/sensevoice-small-int8/model.int8.onnx" "c71f0ce00bec95b07744e116345e33d8cbbe08cef896382cf907bf4b51a2cd51" \
    && sha256_ok "$MODELS_DIR/sensevoice-small-int8/tokens.txt" "f449eb28dc567533d7fa59be34e2abca8784f771850c78a47fb731a31429a1dc" \
    && sha256_ok "$MODELS_DIR/sensevoice-small-int8/silero_vad.onnx" "9e2449e1087496d8d4caba907f23e0bd3f78d91fa552479bb9c23ac09cbb1fd6"; then
    sv_ready=true
  fi
  if sha256_ok "$MODELS_DIR/pyannote-3-fp32-campplus-zh-en-v1/segmentation.onnx" "220ad67ca923bef2fa91f2390c786097bf305bceb5e261d4af67b38e938e1079" \
    && sha256_ok "$MODELS_DIR/pyannote-3-fp32-campplus-zh-en-v1/embedding.onnx" "aa3cfc16963a10586a9393f5035d6d6b57e98d358b347f80c2a30bf4f00ceba2"; then
    diar_ready=true
  fi
  printf '{"venv_ready":%s,"ffmpeg_ready":%s,"sensevoice_ready":%s,"diarization_ready":%s,"mlx_whisper_ready":%s,"venv_python":"%s","models_dir":"%s"}\n' \
    "$venv_ready" "$ffmpeg_ready" "$sv_ready" "$diar_ready" "$mlx_ready" "$VENV_PY" "$MODELS_DIR"
}

case "$CMD" in
  check)
    emit_check
    ;;
  install)
    if ! command -v ffmpeg >/dev/null 2>&1; then
      printf '{"ok":false,"error":"ffmpeg is required; install via brew install ffmpeg"}\n' >&2
      exit 1
    fi
    if [[ ! -x "$VENV_PY" ]]; then
      PY_BIN="$(pick_python || true)"
      if [[ -z "$PY_BIN" ]]; then
        printf '{"ok":false,"error":"Python 3.10-3.13 is required for local audio runtime"}\n' >&2
        exit 1
      fi
      printf '[audio-setup] creating venv with %s\n' "$PY_BIN" >&2
      mkdir -p "$BASE_DIR"
      "$PY_BIN" -m venv "$VENV_DIR"
    fi
    if ! "$VENV_PY" -c "import sherpa_onnx, numpy" >/dev/null 2>&1; then
      printf '[audio-setup] installing sherpa-onnx and numpy\n' >&2
      "$VENV_PY" -m pip install --upgrade pip >/dev/null
      "$VENV_PY" -m pip install sherpa-onnx numpy >&2
    fi
    if [[ "$WITH_MLX_WHISPER" == "true" ]]; then
      if ! "$VENV_PY" -c "import mlx_whisper" >/dev/null 2>&1; then
        printf '[audio-setup] installing optional mlx-whisper\n' >&2
        "$VENV_PY" -m pip install mlx-whisper >&2
      fi
    fi
    for spec in "${MODEL_SPECS[@]}"; do
      IFS='|' read -r rel expected url <<< "$spec"
      dest="$MODELS_DIR/$rel"
      if sha256_ok "$dest" "$expected"; then
        continue
      fi
      mkdir -p "$(dirname "$dest")"
      part="$dest.part"
      rm -f "$part"
      if [[ -n "$MODEL_SOURCE" && -f "$MODEL_SOURCE/$rel" ]]; then
        printf '[audio-setup] copying %s from local cache\n' "$rel" >&2
        cp "$MODEL_SOURCE/$rel" "$part"
      else
        printf '[audio-setup] downloading %s\n' "$rel" >&2
        curl -fL --retry 3 -o "$part" "$url"
      fi
      if ! sha256_ok "$part" "$expected"; then
        rm -f "$part"
        printf '{"ok":false,"error":"sha256 mismatch for %s"}\n' "$rel" >&2
        exit 1
      fi
      mv "$part" "$dest"
    done
    "$VENV_PY" -c "import sherpa_onnx, numpy" >/dev/null
    emit_check
    ;;
  *)
    printf 'Usage: %s <check|install> [--model-source <dir>] [--with-mlx-whisper]\n' "$0" >&2
    exit 2
    ;;
esac
