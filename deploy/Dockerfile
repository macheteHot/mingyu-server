# Runtime image for the Mingyu Server core binary.
# Dependencies are baked in once so container re-creation starts in under a
# second instead of running apk add on every fresh container.
FROM alpine:3.22

RUN apk add --no-cache \
  ca-certificates \
  curl \
  ffmpeg \
  font-noto-cjk \
  su-exec

WORKDIR /config
