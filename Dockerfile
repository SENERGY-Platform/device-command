FROM golang:1.27 AS builder

COPY . /go/src/app
WORKDIR /go/src/app

ENV GO111MODULE=on

# regenerates the committed OpenAPI and AsyncAPI files in docs/, so the image never serves or uploads an outdated spec
RUN go generate ./...

RUN CGO_ENABLED=0 GOOS=linux go build -o app

RUN git log -1 --oneline > version.txt

FROM alpine:latest
WORKDIR /root/
COPY --from=builder /go/src/app/app .
COPY --from=builder /go/src/app/config.json .
COPY --from=builder /go/src/app/version.txt .

EXPOSE 8080

ENTRYPOINT ["./app"]