FROM golang:1.26.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/apt-bot ./cmd/apt-bot \
    && mkdir -p /out/data /out/tmp && chmod 1777 /out/tmp && chown 10001:10001 /out/data

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/apt-bot /apt-bot
COPY --from=build --chown=10001:10001 /out/data /data
COPY --from=build /out/tmp /tmp
USER 10001:10001
ENV SQLITE_PATH=/data/apt-bot.sqlite HTTP_ADDR=:8080
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=40s --retries=3 CMD ["/apt-bot", "healthcheck"]
ENTRYPOINT ["/apt-bot"]
