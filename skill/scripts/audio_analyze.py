#!/usr/bin/env python3
"""Local audio re-transcription, anonymous speaker diarization, and optional voiceprint matching.

Produces independent derivative outputs (transcript.md + result.json) without touching
phone records, the SQLite archive, or source audio files.
"""

from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import wave

import numpy as np
import sherpa_onnx


SAMPLE_RATE = 16000
DEFAULT_MODELS_DIR = Path.home() / ".memova-lan" / "models"
DEFAULT_GO_BIN = Path.home() / ".memova-lan" / "bin" / "memova-lan"


def default_home() -> Path:
    if sys.platform == "win32" and os.environ.get("LOCALAPPDATA"):
        return Path(os.environ["LOCALAPPDATA"]) / "MemovaLan"
    return Path.home() / "Library" / "Application Support" / "MemovaLan"


def log_stage(msg: str) -> None:
    print(f"[memova-audio] {msg}", file=sys.stderr, flush=True)


def fmt_mmss(seconds: float) -> str:
    total = max(0, int(round(seconds)))
    m, s = divmod(total, 60)
    h, m = divmod(m, 60)
    return f"{h:02d}:{m:02d}:{s:02d}" if h else f"{m:02d}:{s:02d}"


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def resolve_recording_audio(go_bin: Path, home: Path, profile: str, recording_id: str) -> list[Path]:
    log_stage(f"resolving audio parts for recording {recording_id}")
    base_cmd = [str(go_bin), "--home", str(home), "--profile", profile]
    proc = subprocess.run(base_cmd + ["assets", "--recording-id", recording_id, "--limit", "200"], capture_output=True, text=True)
    if proc.returncode != 0:
        raise RuntimeError(f"failed to list assets: {proc.stderr.strip()}")
    assets = (json.loads(proc.stdout).get("assets")) or []
    if not assets:
        raise RuntimeError(f"no audio assets found for recording_id={recording_id} (run sync first or check phone scope)")
    assets.sort(key=lambda a: int(a.get("part_index", 0)))
    paths: list[Path] = []
    for asset in assets:
        aid = asset["asset_id"]
        if asset.get("downloaded") and asset.get("local_path") and Path(asset["local_path"]).is_file():
            paths.append(Path(asset["local_path"]))
            continue
        log_stage(f"fetching asset part {asset.get('part_index', 0) + 1}/{len(assets)}")
        fproc = subprocess.run(base_cmd + ["fetch-asset", aid], capture_output=True, text=True)
        if fproc.returncode != 0:
            raise RuntimeError(f"failed to fetch {aid}: {fproc.stderr.strip()}")
        info = json.loads(fproc.stdout)
        paths.append(Path(info["local_path"]))
    return paths


def normalize_and_concat(audio_paths: list[Path], out_wav: Path, tmp_dir: Path) -> float:
    log_stage(f"normalizing {len(audio_paths)} audio file(s) to 16 kHz mono WAV")
    part_wavs: list[Path] = []
    for idx, src in enumerate(audio_paths):
        if not src.is_file():
            raise FileNotFoundError(f"audio file not found: {src}")
        wav_path = tmp_dir / f"part_{idx:03d}.wav"
        cmd = [
            "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
            "-i", str(src), "-ac", "1", "-ar", str(SAMPLE_RATE), "-c:a", "pcm_s16le", str(wav_path),
        ]
        res = subprocess.run(cmd, capture_output=True, text=True)
        if res.returncode != 0:
            raise RuntimeError(f"ffmpeg failed on {src.name}: {res.stderr.strip()}")
        part_wavs.append(wav_path)

    if len(part_wavs) == 1:
        part_wavs[0].replace(out_wav)
    else:
        concat_list = tmp_dir / "concat.txt"
        concat_list.write_text("".join(f"file '{p.as_posix().replace(chr(39), chr(39) + chr(92) + chr(39) + chr(39))}'\n" for p in part_wavs))
        cmd = [
            "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
            "-f", "concat", "-safe", "0", "-i", str(concat_list),
            "-ac", "1", "-ar", str(SAMPLE_RATE), "-c:a", "pcm_s16le", str(out_wav),
        ]
        res = subprocess.run(cmd, capture_output=True, text=True)
        if res.returncode != 0:
            raise RuntimeError(f"ffmpeg concat failed: {res.stderr.strip()}")

    with wave.open(str(out_wav), "rb") as wf:
        return wf.getnframes() / float(wf.getframerate())


def load_wav_float32(wav_path: Path) -> np.ndarray:
    with wave.open(str(wav_path), "rb") as wf:
        assert wf.getnchannels() == 1 and wf.getframerate() == SAMPLE_RATE and wf.getsampwidth() == 2
        raw = wf.readframes(wf.getnframes())
    return np.frombuffer(raw, dtype=np.int16).astype(np.float32) / 32768.0


def l2_normalize(vec: np.ndarray) -> np.ndarray:
    norm = float(np.linalg.norm(vec))
    if norm <= 1e-8:
        return vec
    return vec / norm


def extract_embedding(extractor: sherpa_onnx.SpeakerEmbeddingExtractor, samples: np.ndarray) -> np.ndarray | None:
    if len(samples) < int(0.4 * SAMPLE_RATE):
        return None
    stream = extractor.create_stream()
    stream.accept_waveform(SAMPLE_RATE, samples.tolist())
    stream.input_finished()
    if not extractor.is_ready(stream):
        return None
    emb = np.asarray(extractor.compute(stream), dtype=np.float32)
    return l2_normalize(emb)


def load_voiceprint_vector(path: Path, extractor: sherpa_onnx.SpeakerEmbeddingExtractor, tmp_dir: Path) -> np.ndarray:
    if path.suffix.lower() == ".json":
        data = json.loads(path.read_text())
        raw = data.get("center") or data.get("vector") or data.get("embedding")
        if not isinstance(raw, list) or not raw:
            raise ValueError(f"voiceprint JSON missing center/vector/embedding list: {path}")
        return l2_normalize(np.asarray(raw, dtype=np.float32))
    wav = tmp_dir / "voiceprint_ref.wav"
    normalize_and_concat([path], wav, tmp_dir)
    samples = load_wav_float32(wav)
    emb = extract_embedding(extractor, samples)
    if emb is None:
        raise RuntimeError(f"voiceprint reference sample too short or unreadable: {path}")
    return emb


def run_diarization(
    samples: np.ndarray,
    models_dir: Path,
    num_speakers: int,
    cluster_threshold: float,
) -> list[dict]:
    log_stage("running anonymous speaker diarization (pyannote-3.0 + campplus)")
    seg_model = models_dir / "pyannote-3-fp32-campplus-zh-en-v1" / "segmentation.onnx"
    emb_model = models_dir / "pyannote-3-fp32-campplus-zh-en-v1" / "embedding.onnx"
    cfg = sherpa_onnx.OfflineSpeakerDiarizationConfig(
        segmentation=sherpa_onnx.OfflineSpeakerSegmentationModelConfig(
            pyannote=sherpa_onnx.OfflineSpeakerSegmentationPyannoteModelConfig(model=str(seg_model)),
            num_threads=4,
        ),
        embedding=sherpa_onnx.SpeakerEmbeddingExtractorConfig(model=str(emb_model), num_threads=4),
        clustering=sherpa_onnx.FastClusteringConfig(
            num_clusters=num_speakers if num_speakers > 0 else -1,
            threshold=cluster_threshold,
        ),
        min_duration_on=0.3,
        min_duration_off=0.4,
    )
    if not cfg.validate():
        raise RuntimeError("invalid OfflineSpeakerDiarizationConfig; check diarization model files")
    sd = sherpa_onnx.OfflineSpeakerDiarization(cfg)
    raw = sd.process(samples).sort_by_start_time()
    segments: list[dict] = []
    for seg in raw:
        start = float(seg.start)
        end = float(seg.end)
        if end - start < 0.25:
            continue
        spk = int(seg.speaker)
        if segments and segments[-1]["speaker_num"] == spk and start - segments[-1]["end"] < 0.45 and (end - segments[-1]["start"]) <= 25.0:
            segments[-1]["end"] = end
        else:
            segments.append({"start": start, "end": end, "speaker_num": spk})
    return segments


def match_voiceprint(
    samples: np.ndarray,
    diar_segments: list[dict],
    voiceprint_path: Path,
    models_dir: Path,
    threshold: float,
    label: str,
    tmp_dir: Path,
) -> tuple[str | None, dict[str, float]]:
    log_stage("matching optional voiceprint reference against diarized speaker clusters")
    emb_model = models_dir / "pyannote-3-fp32-campplus-zh-en-v1" / "embedding.onnx"
    ext_cfg = sherpa_onnx.SpeakerEmbeddingExtractorConfig(model=str(emb_model), num_threads=4)
    extractor = sherpa_onnx.SpeakerEmbeddingExtractor(ext_cfg)
    ref_vec = load_voiceprint_vector(voiceprint_path, extractor, tmp_dir)

    by_speaker: dict[int, list[np.ndarray]] = {}
    for seg in diar_segments:
        s0 = max(0, int(seg["start"] * SAMPLE_RATE))
        s1 = min(len(samples), int(seg["end"] * SAMPLE_RATE))
        if s1 - s0 >= int(0.6 * SAMPLE_RATE):
            by_speaker.setdefault(seg["speaker_num"], []).append(samples[s0:s1])

    scores: dict[str, float] = {}
    best_spk: int | None = None
    best_score = -1.0
    for spk, chunks in sorted(by_speaker.items()):
        # Concatenate up to 30s of speech per cluster for stable embedding.
        joined = np.concatenate(chunks)[: 30 * SAMPLE_RATE]
        emb = extract_embedding(extractor, joined)
        if emb is None:
            continue
        score = float(np.dot(ref_vec, emb))
        key = f"speaker_{spk + 1}"
        scores[key] = round(score, 4)
        if score > best_score:
            best_score = score
            best_spk = spk

    if best_spk is not None and best_score >= threshold:
        return f"speaker_{best_spk + 1}", scores
    return None, scores


def build_vad_segments(samples: np.ndarray, models_dir: Path) -> list[dict]:
    log_stage("segmenting speech with Silero VAD")
    vad_model = models_dir / "sensevoice-small-int8" / "silero_vad.onnx"
    cfg = sherpa_onnx.VadModelConfig()
    cfg.silero_vad.model = str(vad_model)
    cfg.silero_vad.min_silence_duration = 0.5
    cfg.silero_vad.min_speech_duration = 0.25
    cfg.sample_rate = SAMPLE_RATE
    vad = sherpa_onnx.VoiceActivityDetector(cfg, buffer_size_in_seconds=60)
    window = cfg.silero_vad.window_size
    segs: list[dict] = []
    for i in range(0, len(samples), window):
        vad.accept_waveform(samples[i : i + window])
        while not vad.empty():
            seg = vad.front
            start = seg.start / float(SAMPLE_RATE)
            dur = len(seg.samples) / float(SAMPLE_RATE)
            segs.append({"start": start, "end": start + dur, "speaker_num": None})
            vad.pop()
    vad.flush()
    while not vad.empty():
        seg = vad.front
        start = seg.start / float(SAMPLE_RATE)
        dur = len(seg.samples) / float(SAMPLE_RATE)
        segs.append({"start": start, "end": start + dur, "speaker_num": None})
        vad.pop()
    if not segs and len(samples) > 0:
        segs.append({"start": 0.0, "end": len(samples) / float(SAMPLE_RATE), "speaker_num": None})
    return segs


def split_long_segments(segments: list[dict], max_dur: float = 25.0) -> list[dict]:
    out: list[dict] = []
    for seg in segments:
        start, end, spk = seg["start"], seg["end"], seg["speaker_num"]
        while end - start > max_dur:
            out.append({"start": start, "end": start + max_dur, "speaker_num": spk})
            start += max_dur
        if end - start >= 0.2:
            out.append({"start": start, "end": end, "speaker_num": spk})
    return out


def transcribe_sensevoice(samples: np.ndarray, segments: list[dict], models_dir: Path, language: str) -> list[dict]:
    log_stage(f"transcribing {len(segments)} segment(s) with SenseVoice (lang={language})")
    sv_dir = models_dir / "sensevoice-small-int8"
    recognizer = sherpa_onnx.OfflineRecognizer.from_sense_voice(
        model=str(sv_dir / "model.int8.onnx"),
        tokens=str(sv_dir / "tokens.txt"),
        num_threads=4,
        use_itn=True,
        language=language,
    )
    results: list[dict] = []
    for seg in split_long_segments(segments):
        s0 = max(0, int(seg["start"] * SAMPLE_RATE))
        s1 = min(len(samples), int(seg["end"] * SAMPLE_RATE))
        if s1 - s0 < int(0.15 * SAMPLE_RATE):
            continue
        stream = recognizer.create_stream()
        stream.accept_waveform(SAMPLE_RATE, samples[s0:s1])
        recognizer.decode_stream(stream)
        text = stream.result.text.strip()
        if text:
            results.append({
                "start": round(seg["start"], 2),
                "end": round(seg["end"], 2),
                "speaker_num": seg["speaker_num"],
                "text": text,
            })
    return results


def transcribe_mlx_whisper(wav_path: Path, diar_segments: list[dict] | None, language: str) -> list[dict]:
    import mlx_whisper  # type: ignore

    log_stage("transcribing with optional mlx-whisper engine")
    kwargs = {}
    if language and language != "auto":
        kwargs["language"] = language
    res = mlx_whisper.transcribe(str(wav_path), **kwargs)
    out: list[dict] = []
    for seg in res.get("segments", []):
        st = float(seg["start"])
        ed = float(seg["end"])
        text = str(seg["text"]).strip()
        if not text:
            continue
        spk_num = None
        if diar_segments:
            best_overlap = 0.0
            for ds in diar_segments:
                overlap = max(0.0, min(ed, ds["end"]) - max(st, ds["start"]))
                if overlap > best_overlap:
                    best_overlap = overlap
                    spk_num = ds["speaker_num"]
        out.append({"start": round(st, 2), "end": round(ed, 2), "speaker_num": spk_num, "text": text})
    return out


def assign_speaker_labels(
    segments: list[dict],
    matched_key: str | None,
    voiceprint_label: str,
) -> tuple[list[dict], int]:
    order: dict[int, str] = {}
    anon_idx = 0
    labeled: list[dict] = []
    for seg in segments:
        spk_num = seg.get("speaker_num")
        if spk_num is None:
            spk_label = None
            raw_id = None
        else:
            raw_id = f"speaker_{spk_num + 1}"
            if spk_num not in order:
                if matched_key == raw_id:
                    order[spk_num] = voiceprint_label
                else:
                    anon_idx += 1
                    order[spk_num] = f"Speaker {anon_idx}"
            spk_label = order[spk_num]
        labeled.append({
            "start": seg["start"],
            "end": seg["end"],
            "speaker_id": raw_id,
            "speaker": spk_label,
            "text": seg["text"],
        })
    return labeled, len(order)


def write_outputs(
    out_dir: Path,
    payload: dict,
) -> tuple[Path, Path]:
    out_dir.mkdir(parents=True, exist_ok=True)
    json_path = out_dir / "result.json"
    md_path = out_dir / "transcript.md"
    json_path.write_text(json.dumps(payload, ensure_ascii=False, indent=2) + "\n")

    lines = [
        "# Local Audio Analysis Derivative",
        "",
        f"- Created: `{payload['created_at']}`",
        f"- Engine: `{payload['engine']}` (`language={payload['language']}`)",
        f"- Duration: `{fmt_mmss(payload['duration_seconds'])}` ({payload['duration_seconds']}s)",
        f"- Diarization: `{'on' if payload['diarized'] else 'off'}` (speakers detected: `{payload['speaker_count']}`)",
    ]
    if payload.get("voiceprint_scores"):
        lines.append(
            f"- Voiceprint match: `{payload.get('voiceprint_matched_speaker') or 'none'}` "
            f"(threshold=`{payload.get('voiceprint_threshold')}`, scores=`{json.dumps(payload['voiceprint_scores'])}`)"
        )
    lines.extend([
        "- Note: Anonymous speaker labels (`Speaker 1`, `Speaker 2`, ...) do not identify real people across files.",
        "",
        "## Transcript",
        "",
    ])
    for seg in payload["segments"]:
        ts = f"[{fmt_mmss(seg['start'])}–{fmt_mmss(seg['end'])}]"
        if seg.get("speaker"):
            lines.append(f"- {ts} **{seg['speaker']}**: {seg['text']}")
        else:
            lines.append(f"- {ts} {seg['text']}")
    lines.append("")
    md_path.write_text("\n".join(lines))
    return md_path, json_path


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--audio", action="append", default=[], help="Audio file path (repeatable, ordered).")
    parser.add_argument("--recording-id", default="", help="Resolve & fetch all parts for this recording ID via memova-lan.")
    parser.add_argument("--home", type=Path, default=default_home())
    parser.add_argument("--profile", default="default")
    parser.add_argument("--go-bin", type=Path, default=DEFAULT_GO_BIN)
    parser.add_argument("--models-dir", type=Path, default=DEFAULT_MODELS_DIR)
    parser.add_argument("--engine", choices=("sensevoice", "mlx-whisper"), default="sensevoice")
    parser.add_argument("--language", default="auto")
    parser.add_argument("--no-diarize", action="store_true")
    parser.add_argument("--num-speakers", type=int, default=-1)
    parser.add_argument("--cluster-threshold", type=float, default=0.5)
    parser.add_argument("--voiceprint", type=Path, default=None)
    parser.add_argument("--voiceprint-threshold", type=float, default=0.50)
    parser.add_argument("--voiceprint-label", default="Me")
    parser.add_argument("--out-dir", type=Path, default=None)
    args = parser.parse_args()

    if not args.audio and not args.recording_id:
        parser.error("provide either --audio <path> or --recording-id <id>")

    if args.recording_id:
        audio_paths = resolve_recording_audio(args.go_bin, args.home, args.profile, args.recording_id)
        slug = re.sub(r"[^A-Za-z0-9._-]+", "_", args.recording_id)
    else:
        audio_paths = [Path(p).expanduser().resolve() for p in args.audio]
        slug = re.sub(r"[^A-Za-z0-9._-]+", "_", audio_paths[0].stem)

    source_meta = [{"path": str(p), "size_bytes": p.stat().st_size, "sha256": sha256_file(p)} for p in audio_paths]

    with tempfile.TemporaryDirectory(prefix="memova-audio-") as td:
        tmp_dir = Path(td)
        wav_path = tmp_dir / "combined.wav"
        duration = normalize_and_concat(audio_paths, wav_path, tmp_dir)
        samples = load_wav_float32(wav_path)

        diar_segments: list[dict] | None = None
        matched_key: str | None = None
        voiceprint_scores: dict[str, float] = {}
        if not args.no_diarize:
            diar_segments = run_diarization(samples, args.models_dir, args.num_speakers, args.cluster_threshold)
            if args.voiceprint:
                matched_key, voiceprint_scores = match_voiceprint(
                    samples,
                    diar_segments,
                    args.voiceprint.expanduser().resolve(),
                    args.models_dir,
                    args.voiceprint_threshold,
                    args.voiceprint_label,
                    tmp_dir,
                )

        if args.engine == "sensevoice":
            base_segs = diar_segments if (diar_segments is not None and len(diar_segments) > 0) else build_vad_segments(samples, args.models_dir)
            raw_results = transcribe_sensevoice(samples, base_segs, args.models_dir, args.language)
        else:
            raw_results = transcribe_mlx_whisper(wav_path, diar_segments, args.language)

    labeled_segments, speaker_count = assign_speaker_labels(raw_results, matched_key, args.voiceprint_label)
    ts = dt.datetime.now(dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    out_dir = args.out_dir or (args.home / args.profile / "derivatives" / f"{ts}-{slug}")
    payload = {
        "created_at": dt.datetime.now(dt.timezone.utc).isoformat(),
        "recording_id": args.recording_id or None,
        "sources": source_meta,
        "duration_seconds": round(duration, 2),
        "engine": args.engine,
        "language": args.language,
        "diarized": not args.no_diarize,
        "speaker_count": speaker_count,
        "voiceprint_matched_speaker": args.voiceprint_label if matched_key else None,
        "voiceprint_matched_cluster": matched_key,
        "voiceprint_threshold": args.voiceprint_threshold if args.voiceprint else None,
        "voiceprint_scores": voiceprint_scores,
        "segments": labeled_segments,
    }
    md_path, json_path = write_outputs(out_dir, payload)
    summary = {
        "output_dir": str(out_dir),
        "markdown_path": str(md_path),
        "json_path": str(json_path),
        "duration_seconds": payload["duration_seconds"],
        "engine": payload["engine"],
        "diarized": payload["diarized"],
        "speaker_count": speaker_count,
        "segment_count": len(labeled_segments),
        "voiceprint_matched_speaker": payload["voiceprint_matched_speaker"],
        "voiceprint_scores": voiceprint_scores,
        "segments_preview": labeled_segments[:5],
    }
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
