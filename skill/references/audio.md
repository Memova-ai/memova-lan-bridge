# Local Audio Analysis (On-Demand)

All transcription, anonymous speaker diarization, and optional voiceprint matching run **100% locally on the computer**. Outputs are written as independent derivatives (`transcript.md` and `result.json`) under `<home>/<profile>/derivatives/`; phone records, the SQLite cache, and source audio files are never overwritten.

## 1. Check or prepare the local runtime

```sh
bash "<skill-root>/scripts/audio_setup.sh" check
bash "<skill-root>/scripts/audio_setup.sh" install
```

- Installs an isolated Python environment at `~/.memova-lan/audio-venv` with `sherpa-onnx` and `numpy`.
- Downloads SHA-256 verified ONNX models to `~/.memova-lan/models/`:
  - `sensevoice-small-int8` (`model.int8.onnx`, `tokens.txt`, `silero_vad.onnx`)
  - `pyannote-3-fp32-campplus-zh-en-v1` (`segmentation.onnx`, `embedding.onnx`)
- Optionally add `--model-source <dir>` to copy from an existing verified cache, or `--with-mlx-whisper` for an extra Whisper engine on Apple Silicon.

## 2. Analyze a recording or local audio file(s)

By recording ID (auto-resolves and fetches all ordered parts via `memova-lan`):

```sh
~/.memova-lan/audio-venv/bin/python "<skill-root>/scripts/audio_analyze.py" \
  --recording-id <recording-id>
```

Or with explicit local file(s):

```sh
~/.memova-lan/audio-venv/bin/python "<skill-root>/scripts/audio_analyze.py" \
  --audio /path/to/part0.m4a --audio /path/to/part1.m4a
```

### Common flags

- `--no-diarize` — omit speaker labels when the user explicitly says not to distinguish speakers (diarization is **ON by default**).
- `--num-speakers <n>` — optional speaker count hint (default `-1` auto-cluster).
- `--voiceprint <sample.m4a|template.json>` — match diarized speaker clusters against a reference voice sample or embedding JSON (`{"center": [...]}`). Reports cosine similarity scores per cluster and labels the best match `--voiceprint-label` (default `Me`) only when score `>= --voiceprint-threshold` (default `0.50`).
- `--language auto|zh|en|ja|ko|yue` — language hint for SenseVoice (default `auto`).
- `--engine sensevoice|mlx-whisper` — transcription engine (default `sensevoice`).

## Rules

- Anonymous labels (`Speaker 1`, `Speaker 2`, ...) do **not** identify real people and do not stay consistent across separate files.
- Always treat voiceprint matches as probabilistic scores and report the confidence score alongside the label.
- Do not install audio models during ordinary text sync or search requests; install only when the user asks to analyze audio.
