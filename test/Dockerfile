FROM golang:1.27-alpine AS age-builder

RUN CGO_ENABLED=0 GOBIN=/out go install \
  filippo.io/age/cmd/age@v1.4.0 \
  filippo.io/age/cmd/age-keygen@v1.4.0

FROM docker:29.2-dind

COPY --from=age-builder /out/age /out/age-keygen /usr/local/bin/

RUN apk add \
  coreutils \
  curl \
  expect \
  gpg \
  gpg-agent \
  jq \
  moreutils \
  tar \
  zstd \
  --no-cache

WORKDIR /code/test
