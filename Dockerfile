# fake-data-gen: static Go binary on distroless (nonroot).
# The build always runs natively ($BUILDPLATFORM) and cross-compiles, so linux/arm64 needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY main.go ./
COPY data ./data
COPY internal ./internal
# printed by --version; the publish workflow passes the commit
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/fake-data-gen .

FROM gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/fake-data-gen /fake-data-gen
ENTRYPOINT ["/fake-data-gen"]
