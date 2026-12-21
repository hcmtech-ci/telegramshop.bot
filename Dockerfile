FROM python:3.12-slim

ENV PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1
WORKDIR /opt/telegramshop.bot
RUN groupadd --gid 10001 shopbot \
    && useradd --uid 10001 --gid 10001 --no-create-home --shell /usr/sbin/nologin shopbot
COPY requirements.txt .
RUN python -m pip install --no-cache-dir -r requirements.txt
COPY app/ app/
COPY scripts/ scripts/
COPY run.py .
USER 10001:10001
ENTRYPOINT ["sh", "-c", "umask 077; exec \"$@\"", "telegramshop"]
