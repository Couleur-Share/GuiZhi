"""归知服务端本地转写 Sidecar（guizhi-asr）：OpenAI 兼容的 /v1/audio/transcriptions。

基于桌面端的 apps/desktop-go/funasr_server.py（iic/SenseVoiceSmall + fsmn-vad + 按需 cam++ 说话人分离），
逻辑保持一致：use_itn 出标点与逆文本归一化，sentence_timestamp 让 AutoModel 给出 VAD 句级时间轴。

与桌面版的差异（服务端容器场景）：
1. guizhi-server 是 distroless 镜像，没有 ffmpeg，会把 .mp4 / .m4a / .webm 原文件直接上传；
   所以这里用镜像内的 ffmpeg 先转成 16kHz 单声道 WAV 再推理（已是该格式的 WAV 直接跳过转码）。
2. 端点用同步函数在线程池里跑：长转写期间 /v1/models（健康检查）仍可响应；推理本身用锁串行。
3. 支持 --preload：只下载并加载模型后退出，供镜像构建 / 部署预热模型缓存卷。

构建上下文是仓库根目录：docker build -f apps/server/asr/Dockerfile -t guizhi-asr:local .
"""
import argparse
import os
import re
import shutil
import subprocess
import tempfile
import threading
import time

import soundfile as sf
import uvicorn
from fastapi import FastAPI, File, Form, HTTPException, UploadFile
from fastapi.responses import JSONResponse, PlainTextResponse
from funasr import AutoModel

MODEL_SPECS = {
    "sensevoice": (
        "iic/SenseVoiceSmall",
        "FunAudioLLM/SenseVoiceSmall",
        ("model.pt",),
    ),
    "vad": (
        "iic/speech_fsmn_vad_zh-cn-16k-common-pytorch",
        "funasr/fsmn-vad",
        ("model.pt",),
    ),
    "spk": (
        "iic/speech_campplus_sv_zh-cn_16k-common",
        "funasr/campplus",
        ("campplus_cn_common.bin", "model.pt"),
    ),
}
# VAD 单段时长上限（毫秒），与 funasr-server 的取值保持一致
VAD_MAX_SEGMENT_MS = 30000
# ffmpeg 转码超时（秒）：超长视频的音轨抽取也应在此内完成
FFMPEG_TIMEOUT_SECONDS = 600


def _has_complete_weights(directory, weight_files):
    if not os.path.isdir(directory):
        return False
    if not os.path.isfile(os.path.join(directory, "config.yaml")):
        return False
    for name in weight_files:
        p = os.path.join(directory, name)
        if os.path.isfile(p) and os.path.getsize(p) > 0:
            return True
    return False


def resolve_checkpoint(spec_key):
    """本地缓存优先（零联网，避免重启或切换说话人模式时触发 ModelScope 限流）；首次缺失时 ModelScope → HuggingFace 自动回退。"""
    ms_id, hf_id, weight_files = MODEL_SPECS[spec_key]
    cache_root = os.environ.get("MODELSCOPE_CACHE") or "/models"
    candidates = (
        os.path.join(cache_root, "models", *ms_id.split("/")),
        os.path.join(cache_root, "models", ms_id.replace("/", "--"), "snapshots", "master"),
        os.path.join(cache_root, "hf", hf_id.replace("/", "--")),
    )
    for cand in candidates:
        if _has_complete_weights(cand, weight_files):
            return cand

    try:
        from modelscope.hub.snapshot_download import snapshot_download as ms_download

        path = ms_download(ms_id)
        if _has_complete_weights(path, weight_files):
            return path
    except Exception as exc:
        print(
            "[guizhi-asr] ModelScope download failed for %s (%s), falling back to HuggingFace %s"
            % (ms_id, exc, hf_id),
            flush=True,
        )

    from huggingface_hub import snapshot_download as hf_download

    hf_dir = os.path.join(cache_root, "hf", hf_id.replace("/", "--"))
    return hf_download(hf_id, local_dir=hf_dir)

RICH_TAG = re.compile(r"<\|([^|]*)\|>")
LANGUAGE_TAGS = ("zh", "en", "yue", "ja", "ko", "nospeech")


def strip_tags(text):
    """剥掉 SenseVoice 的富文本标签（语种 / 情感 / 音频事件）。"""
    return RICH_TAG.sub("", text or "").strip()


def detect_language(raw_text):
    for tag in RICH_TAG.findall(raw_text or ""):
        if tag in LANGUAGE_TAGS:
            return tag
    return "unknown"


def sentence_text(sentence):
    """开了说话人分离时字段名是 sentence，没开时是 text。"""
    return strip_tags(sentence.get("sentence") or sentence.get("text") or "")


def speaker_label(spk):
    """聚类编号从 0 起，展示给人看的从 1 起。"""
    try:
        return "说话人 %d" % (int(spk) + 1)
    except (TypeError, ValueError):
        return "说话人 1"


def build_segments(result, diarize):
    """把 sentence_info 转成 OpenAI 的 segments（毫秒转秒）。"""
    segments = []
    for index, sentence in enumerate(result.get("sentence_info") or []):
        text = sentence_text(sentence)
        if not text:
            continue
        segment = {
            "id": index,
            "start": round(sentence.get("start", 0) / 1000, 3),
            "end": round(sentence.get("end", 0) / 1000, 3),
            "text": text,
            "words": [],
        }
        if diarize and sentence.get("spk") is not None:
            segment["speaker"] = speaker_label(sentence.get("spk"))
        segments.append(segment)
    return segments


def build_diarized_text(result):
    """按说话人把相邻分段并成对话体。

    VAD 是按停顿切的，一段独白本来就会切成十几条；不按说话人合并的话，
    正文会碎成几十行「说话人 1：半句话」。
    """
    lines = []
    current = None
    buffer = []
    for sentence in result.get("sentence_info") or []:
        text = sentence_text(sentence)
        if not text:
            continue
        spk = sentence.get("spk")
        if buffer and spk != current:
            lines.append("%s：%s" % (speaker_label(current), "".join(buffer)))
            buffer = []
        current = spk
        buffer.append(text)
    if buffer:
        lines.append("%s：%s" % (speaker_label(current), "".join(buffer)))
    return "\n\n".join(lines)


def resolve_ncpu():
    """torch 线程数。

    funasr 默认 4，而 CPU 上它把批处理整个关掉了（auto_model.py 里
    device == "cpu" 时直接把 batch_size 置 0），每个 VAD 段单独前向，
    只能靠线程数要速度。实测 301 秒音频：4 线程 14.6s、12 线程 12.6s、16 线程 10.8s，
    带说话人分离时 4 线程 30.3s、12 线程 26.1s。
    收益有限（延迟受限，不是吞吐受限），所以不把机器占满——留出余量，
    转写跑几分钟期间整台机器不该卡。
    """
    total = os.cpu_count() or 8
    return min(max(total // 2, 4), 12)


def make_progress_reporter():
    """每处理完一段就往 stdout 打一次心跳，便于从容器日志判断服务是否还在动。

    funasr 的 progress_callback 在 VAD 路径下 total 恒为 1（每段单独成批），
    给不出分母，所以这里只做心跳不做百分比——写死的分母只会骗人。
    节流到最多每秒一条：一小时的音频有几百段，全打会把日志尾巴冲掉。
    """
    last = [0.0]

    def report(current, total):
        now = time.time()
        if now - last[0] >= 1.0:
            last[0] = now
            print("[guizhi-asr] tick", flush=True)

    return report


def probe_duration(audio_path):
    try:
        return round(float(sf.info(audio_path).duration), 3)
    except Exception:
        return 0.0


def is_wav16k_mono(path):
    """已经是 16kHz 单声道 WAV 时无需转码（静音连通性测试样本即属此类）。"""
    try:
        info = sf.info(path)
        return (
            os.path.splitext(path)[1].lower() == ".wav"
            and info.format == "WAV"
            and info.samplerate == 16000
            and info.channels == 1
        )
    except Exception:
        return False


def prepare_wav16k(src_path):
    """把任意音视频转成 16kHz 单声道 WAV，返回 (可用路径, 需清理的临时转码文件或 None)。

    输入本身已是 16kHz 单声道 WAV 时直接返回原路径、不转码。
    ffmpeg 失败返回 400（输入不可解码），缺少 ffmpeg 或超时返回 500 / 504。
    """
    if is_wav16k_mono(src_path):
        return src_path, None
    fd, wav_path = tempfile.mkstemp(suffix=".wav")
    os.close(fd)
    try:
        proc = subprocess.run(
            [
                "ffmpeg", "-nostdin", "-y", "-loglevel", "error",
                "-i", src_path, "-vn", "-ac", "1", "-ar", "16000", "-f", "wav", wav_path,
            ],
            capture_output=True,
            text=True,
            timeout=FFMPEG_TIMEOUT_SECONDS,
        )
    except FileNotFoundError:
        _remove_quietly(wav_path)
        raise HTTPException(500, "转写镜像缺少 ffmpeg，无法转码音视频")
    except subprocess.TimeoutExpired:
        _remove_quietly(wav_path)
        raise HTTPException(504, "ffmpeg 转码超时（%d 秒）" % FFMPEG_TIMEOUT_SECONDS)
    if proc.returncode != 0:
        _remove_quietly(wav_path)
        detail = (proc.stderr or "").strip()[-300:]
        raise HTTPException(400, "无法解码上传的音视频文件：%s" % (detail or "ffmpeg 退出码 %d" % proc.returncode))
    return wav_path, wav_path


def _remove_quietly(path):
    try:
        os.unlink(path)
    except OSError:
        pass


def build_model(device, diarize):
    asr_dir = resolve_checkpoint("sensevoice")
    vad_dir = resolve_checkpoint("vad")
    kwargs = {
        "model": asr_dir,
        "vad_model": vad_dir,
        "vad_kwargs": {"max_single_segment_time": VAD_MAX_SEGMENT_MS},
        "device": device,
        "ncpu": resolve_ncpu(),
        "disable_update": True,
    }
    if diarize:
        kwargs["spk_model"] = resolve_checkpoint("spk")
    return AutoModel(**kwargs)


def create_app(model_name, device):
    app = FastAPI(title="GuiZhi Transcription Server")

    # 说话人模型不能常驻：AutoModel 只要带了 spk_model，每次推理都会对每个
    # VAD 子段跑一遍声纹提取（funasr 只判模型在不在，return_spk_res 只管
    # 最后输不输出标签），实测 28 秒音频多花约 2.6 秒且随时长线性增长。
    # 所以按请求切换，模式变了就重建（模型文件已在本地缓存，重载约 6.5 秒）。
    state = {"model": None, "diarize": None}
    # 推理在线程池里跑（保持 /v1/models 可响应），用锁串行：模型重建与 generate 都不可并发
    infer_lock = threading.Lock()

    def ensure_model(diarize):
        if state["model"] is None or state["diarize"] != diarize:
            print(
                "[guizhi-asr] loading SenseVoiceSmall on %s (diarize=%s)"
                % (device, diarize),
                flush=True,
            )
            state["model"] = build_model(device, diarize)
            state["diarize"] = diarize
            print("[guizhi-asr] model ready", flush=True)
        return state["model"]

    # 在 uvicorn 起监听之前把模型加载完：调用方以 /v1/models 可达作为
    # 「服务就绪」的判据，端口先开会让首次转写撞上模型加载。
    ensure_model(False)

    @app.get("/v1/models")
    async def list_models():
        return JSONResponse(
            {"object": "list", "data": [{"id": model_name, "object": "model"}]}
        )

    @app.post("/v1/audio/transcriptions")
    def transcriptions(
        file: UploadFile = File(...),
        model: str = Form(default=""),
        language: str = Form(default=""),
        response_format: str = Form(default="json"),
        diarize: str = Form(default=""),
    ):
        if model and model != model_name:
            raise HTTPException(
                400, "Unknown model '%s', expected '%s'" % (model, model_name)
            )
        want_diarize = diarize.strip().lower() in ("1", "true", "yes")

        suffix = os.path.splitext(file.filename or "")[1] or ".wav"
        tmp_path = None
        wav_temp = None
        try:
            with tempfile.NamedTemporaryFile(delete=False, suffix=suffix) as tmp:
                tmp_path = tmp.name
                shutil.copyfileobj(file.file, tmp)
            # .mp4 / .m4a / .webm / 非 16k 单声道音频先转成临时 WAV（已是 16k 单声道 WAV 则跳过）
            audio_path, wav_temp = prepare_wav16k(tmp_path)

            with infer_lock:
                asr_model = ensure_model(want_diarize)
                kwargs = {
                    "input": audio_path,
                    "batch_size": 1,
                    "use_itn": True,
                    "sentence_timestamp": True,
                }
                if language:
                    kwargs["language"] = language
                results = asr_model.generate(
                    progress_callback=make_progress_reporter(), **kwargs
                )
            duration = probe_duration(audio_path)
        finally:
            if tmp_path:
                _remove_quietly(tmp_path)
            if wav_temp:
                _remove_quietly(wav_temp)

        # 静音样本（连通性测试用）会走到这里：results 为空或 text 为空串
        result = results[0] if results else {}
        raw_text = result.get("text", "")
        # 分离模式下正文改成对话体，三种 response_format 保持一致
        text = build_diarized_text(result) if want_diarize else strip_tags(raw_text)

        if response_format == "text":
            return PlainTextResponse(text)
        if response_format == "verbose_json":
            return JSONResponse(
                {
                    "task": "transcribe",
                    "language": detect_language(raw_text),
                    "duration": duration,
                    "text": text,
                    "segments": build_segments(result, want_diarize),
                }
            )
        return JSONResponse({"text": text})

    return app


def prepare_asr_temp_dir():
    """在可写的 /models 卷下准备临时目录并清理上次崩溃残留，避免大体积视频上传撑满内存 tmpfs。"""
    if os.environ.get("TMPDIR"):
        return
    models_root = os.environ.get("MODELSCOPE_CACHE") or "/models"
    if not os.path.isdir(models_root) or not os.access(models_root, os.W_OK):
        return
    tmp_dir = os.path.join(models_root, "tmp")
    os.makedirs(tmp_dir, mode=0o700, exist_ok=True)
    for name in os.listdir(tmp_dir):
        target = os.path.join(tmp_dir, name)
        try:
            if os.path.isdir(target) and not os.path.islink(target):
                shutil.rmtree(target, ignore_errors=True)
            else:
                os.unlink(target)
        except OSError:
            pass
    os.environ["TMPDIR"] = tmp_dir
    tempfile.tempdir = tmp_dir


def main():
    prepare_asr_temp_dir()
    parser = argparse.ArgumentParser(description="GuiZhi local transcription server")
    parser.add_argument("--host", default="0.0.0.0")
    parser.add_argument("--port", type=int, default=8620)
    parser.add_argument("--model", default="sensevoice")
    parser.add_argument("--device", default="cpu")
    parser.add_argument(
        "--preload",
        action="store_true",
        help="只下载并加载默认模型后退出（构建 / 部署预热模型缓存）",
    )
    parser.add_argument(
        "--preload-spk",
        action="store_true",
        help="配合 --preload：同时预热 cam++ 说话人分离模型",
    )
    args = parser.parse_args()

    if args.preload:
        build_model(args.device, False)
        if args.preload_spk:
            build_model(args.device, True)
        print("[guizhi-asr] preload done", flush=True)
        return

    uvicorn.run(
        create_app(args.model, args.device),
        host=args.host,
        port=args.port,
        log_level="info",
    )


if __name__ == "__main__":
    main()
