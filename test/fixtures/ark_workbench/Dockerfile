FROM golang:1.26-bookworm AS build
WORKDIR /app
COPY go.mod go.sum ./
COPY internal ./internal
COPY sdk ./sdk
COPY static ./static
COPY test/fixtures/ark_workbench ./test/fixtures/ark_workbench
RUN CGO_ENABLED=0 go build -buildvcs=false -o /fixture ./test/fixtures/ark_workbench
FROM debian:bookworm-slim
COPY --from=build /fixture /fixture
COPY test/fixtures/ark_audio/sample.wav test/fixtures/ark_audio/rates.md test/fixtures/ark_embeddings/pricing.md /fixtures/
ENTRYPOINT ["/fixture"]
