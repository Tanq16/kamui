FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS builder

WORKDIR /app

RUN apk add --no-cache git curl make libcap-setcap

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS TARGETARCH VERSION=dev-build

RUN make assets && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
      -ldflags="-s -w -X 'main.Version=${VERSION}'" \
      -o /app/kamui . && \
    setcap cap_net_bind_service=+ep /app/kamui

FROM alpine:3.24.4

WORKDIR /app
COPY --from=builder /app/kamui .

RUN apk add --no-cache ca-certificates tzdata libcap-getcap && \
    getcap /app/kamui | grep -q cap_net_bind_service && \
    apk del libcap-getcap

ENV HOME=/data
VOLUME ["/data"]
EXPOSE 53/udp 53/tcp 8053
ENTRYPOINT ["./kamui"]
CMD ["-config", "/data", "-listen", "0.0.0.0:8053"]
