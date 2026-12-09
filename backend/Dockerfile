FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY payment ./payment
COPY migrations ./migrations
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -o /out/agiadmin ./cmd/agiadmin

FROM alpine:3.23
COPY --from=build /out/agiadmin /usr/local/bin/agiadmin
USER 65534:65534
ENTRYPOINT ["agiadmin"]
CMD ["serve"]
