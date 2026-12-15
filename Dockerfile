# Service image. The build disables CGO. The image contains no secrets.

FROM --platform=$BUILDPLATFORM public.ecr.aws/docker/library/golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -o /out/mp4recover-svc ./cmd/mp4recover-svc

FROM public.ecr.aws/docker/library/alpine:3.22
RUN apk add --no-cache ca-certificates \
    && adduser -D -H -u 65532 app
COPY --from=build /out/mp4recover-svc /usr/local/bin/mp4recover-svc
USER 65532
EXPOSE 8080
ENTRYPOINT ["mp4recover-svc"]
