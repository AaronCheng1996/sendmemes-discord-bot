FROM python:3.12-slim

# onnxruntime uploads usage telemetry to Microsoft by default. Nothing is to
# leave this host, so it is off for the build's self-test and at run time.
ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    ORT_DISABLE_TELEMETRY=1

RUN useradd --uid 10001 --no-create-home --shell /usr/sbin/nologin ocr

WORKDIR /app

COPY requirements.txt .
RUN pip install -r requirements.txt

COPY worker.py .

# RapidOCR downloads a model on the first read that needs it. Reading a test
# line with every setup the worker offers bakes them all in, so a running
# container never reaches the model host and switching OCR_MODEL needs no
# download. It also fails the build if the OCR cannot read.
RUN python -c "import worker; worker.self_test()"

USER ocr

CMD ["python", "worker.py"]
