# Build with --platform=linux/amd64 to match the sandbox.
FROM node:24.24.0-trixie-slim@sha256:dba4ec110a0d6a2f5c030319586a231e634325e344b80577e25f9cbf303aa6f7 AS frontend
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci --no-fund --no-audit
COPY web/ ./
COPY testdata/ ../testdata/
RUN npm run build

FROM golang:1.27-bookworm@sha256:dc0963f32053e4bc451d24d87e3892d42d01021b61f093e98eb95c0352bb84b0 AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify

FROM go AS evaluator
COPY cmd/ripple-eval/ cmd/ripple-eval/
COPY internal/evalrun/ internal/evalrun/
COPY internal/policy/ internal/policy/
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -trimpath -o /out/ripple-eval ./cmd/ripple-eval \
    && cd /out && test "$(wc -c < ripple-eval)" -le 8388608 \
    && sha256sum ripple-eval > ripple-eval.sha256

FROM scratch AS artifact
COPY --from=evaluator /out/ /

FROM go AS service
# Extract the headers and linker symlink matching Bookworm's libz.so.1.
RUN curl -fsSL --retry 3 https://deb.debian.org/debian/pool/main/z/zlib/zlib1g-dev_1.2.13.dfsg-1_amd64.deb -o /tmp/z.deb \
    && echo "f9ce531f60cbd5df37996af9370e0171be96902a17ec2bdbd8d62038c354094f  /tmp/z.deb" | sha256sum -c - \
    && dpkg-deb -x /tmp/z.deb /
# Compile the database engine's C code in a layer that source changes keep.
RUN CGO_ENABLED=1 go build -mod=readonly -trimpath github.com/dolthub/doltlite-driver
COPY fixtures.go ./
COPY cmd/ripple/ cmd/ripple/
COPY internal/ internal/
COPY testdata/ testdata/
COPY schemes/ schemes/
COPY web/dist.go web/
COPY --from=frontend /src/web/dist/ web/dist/
RUN CGO_ENABLED=1 go build -mod=readonly -trimpath -o /out/ripple ./cmd/ripple

FROM debian:bookworm-slim@sha256:734a72b3d6142a71993b4bc580ca01d8ca687f77a2c422d96a961d3376b179bc
WORKDIR /opt/ripple
COPY --from=service /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=service /out/ripple .
COPY --from=evaluator /out/ ./
COPY deploy/start .
RUN sha256sum -c ripple-eval.sha256 && install -d -m 0700 -o 10001 -g 10001 /data
ENV RIPPLE_DATA_DIR=/data RIPPLE_ADDR=:8080 RIPPLE_EVALUATOR=/opt/ripple/ripple-eval
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/opt/ripple/start"]
