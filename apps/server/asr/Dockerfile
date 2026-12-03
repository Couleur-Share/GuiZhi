# 归知服务端本地转写 Sidecar（guizhi-asr）：SenseVoiceSmall + fsmn-vad（+ cam++ 说话人分离），OpenAI 兼容接口。
# 构建上下文是仓库根目录：
#   docker build -f apps/server/asr/Dockerfile -t guizhi-asr:local .
# 预热模型缓存（可选，避免首次转写时联网下载）：
#   docker run --rm -v guizhi-asr-models:/models guizhi-asr:local --preload --preload-spk
FROM python:3.12-slim-bookworm

RUN apt-get update \
    && apt-get install -y --no-install-recommends ffmpeg libsndfile1 ca-certificates \
    && rm -rf /var/lib/apt/lists/*

# 先装 CPU 版 PyTorch：默认 PyPI 会拉数 GB 的 CUDA 包
RUN pip install --no-cache-dir torch torchaudio --index-url https://download.pytorch.org/whl/cpu
RUN pip install --no-cache-dir funasr modelscope soundfile fastapi "uvicorn[standard]" python-multipart

# 与 guizhi-server 同为非 root（65532），模型缓存卷 /models 可写
RUN mkdir -p /app /models && chown 65532:65532 /app /models
COPY apps/server/asr/asr_server.py /app/asr_server.py

ENV HOME=/tmp \
    MODELSCOPE_CACHE=/models \
    PYTHONIOENCODING=utf-8 \
    PYTHONUNBUFFERED=1

VOLUME ["/models"]
EXPOSE 8620
USER 65532:65532

HEALTHCHECK --interval=30s --timeout=5s --start-period=180s --retries=5 \
    CMD ["python", "-c", "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8620/v1/models', timeout=3)"]

ENTRYPOINT ["python", "/app/asr_server.py"]
CMD ["--host", "0.0.0.0", "--port", "8620", "--model", "sensevoice", "--device", "cpu"]
