# KVKK Kalkanı konteyner imajı.
#
#   docker build -t kvkk-kalkan .
#   docker run --rm -p 127.0.0.1:8787:8787 -v kalkan-veri:/veri \
#     -e OPENAI_API_KEY -e KALKAN_PAROLA --read-only --cap-drop ALL \
#     --security-opt no-new-privileges kvkk-kalkan
#
# Ayrıntı ve güvenli kurulum: README, "Docker ile" bölümü.

# Taban imajlar özetle sabitlenir; Dependabot günceller.
FROM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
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
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/kalkan /kalkan
COPY --from=build --chown=65532:65532 /out/veri /veri
WORKDIR /veri
VOLUME /veri
EXPOSE 8787
USER 65532:65532
# Kabuk yok; sağlık yoklamasını program yapar. HTTPS ile başlatılan
# konteynerde (-tls-sertifika) compose'da test'e "-https" ekleyin.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/kalkan", "saglik"]
ENTRYPOINT ["/kalkan"]
CMD ["baslat", "-adres", "0.0.0.0:8787"]
