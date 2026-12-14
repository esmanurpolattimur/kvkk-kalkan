# KVKK Kalkanı konteyner imajı.
#
#   docker build -t kvkk-kalkan .
#   docker run --rm -p 127.0.0.1:8787:8787 -v kalkan-veri:/veri \
#     -e OPENAI_API_KEY -e KALKAN_PAROLA --read-only --cap-drop ALL \
#     --security-opt no-new-privileges kvkk-kalkan
#
# Ayrıntı ve güvenli kurulum: README, "Docker ile" bölümü.

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/kalkan ./cmd/kalkan \
 && mkdir -p /out/veri

# distroless: kabuk, paket yöneticisi ya da başka program yok; root olmayan
# kullanıcı (65532) ile çalışır.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/kalkan /kalkan
COPY --from=build --chown=65532:65532 /out/veri /veri
WORKDIR /veri
VOLUME /veri
EXPOSE 8787
USER 65532:65532
ENTRYPOINT ["/kalkan"]
CMD ["baslat", "-adres", "0.0.0.0:8787"]
