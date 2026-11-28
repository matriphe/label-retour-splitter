FROM golang:1.22-bookworm AS build

ARG APP_VERSION=dev
WORKDIR /src
COPY go.mod main.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${APP_VERSION}" -o /out/lrs .

FROM runtime

COPY --from=build /out/lrs /usr/local/bin/lrs
WORKDIR /data
ENTRYPOINT ["lrs"]
