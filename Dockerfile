FROM golang:1.24-alpine AS build

RUN apk add --no-cache ca-certificates

WORKDIR /src
ENV CGO_ENABLED=0

COPY go.mod ./
RUN go mod download

COPY . .
ARG VERSION=dev
RUN go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/github-activity ./cmd/github-activity

FROM scratch

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/github-activity /github-activity

ENTRYPOINT ["/github-activity"]
CMD ["action"]
