# Build the dependencies in a venv, strip what the service never loads, then
# copy only the venv into a clean image.
FROM python:3.14-slim AS deps
ENV PIP_DISABLE_PIP_VERSION_CHECK=1
RUN apt-get update && apt-get install -y --no-install-recommends binutils && rm -rf /var/lib/apt/lists/*
COPY requirements.txt /tmp/requirements.txt
RUN python -m venv --without-pip /venv \
 && pip --python /venv/bin/python install --no-cache-dir --no-compile -r /tmp/requirements.txt \
 && find /venv -depth -type d \( -name tests -o -name __pycache__ \) -exec rm -rf {} + \
 && find /venv -name '*.so*' -type f -exec strip --strip-unneeded {} + \
 && python -m compileall -q -j 0 /venv/lib

FROM python:3.14-slim
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1 PATH=/venv/bin:$PATH
COPY --from=deps /venv /venv
WORKDIR /app
COPY app.py .
RUN useradd --system --uid 10001 collector
USER collector
EXPOSE 8090
CMD ["uvicorn", "app:app", "--host", "0.0.0.0", "--port", "8090", "--no-access-log", "--timeout-graceful-shutdown", "5"]
