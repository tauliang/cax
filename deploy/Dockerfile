FROM node:24.15.0-bookworm-slim@sha256:4e6b70dd6cbfc88c8157ba19aa3d9f9cce6ba4703576d55459e45efcbc9c5f5d AS web
WORKDIR /build/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts
COPY web/ ./
RUN npm run build

FROM node:24.15.0-bookworm-slim@sha256:4e6b70dd6cbfc88c8157ba19aa3d9f9cce6ba4703576d55459e45efcbc9c5f5d AS reviewer-web
WORKDIR /build/agency-web
COPY agency-web/package.json agency-web/package-lock.json ./
RUN npm ci --ignore-scripts
COPY agency-web/ ./
COPY web/src/foundation.css /build/web/src/foundation.css
RUN npm run build

FROM golang:1.26.10-bookworm@sha256:23ce71337b726608afb1bc00986e630a05034a87a87ea1fc2cd1ae5cf33387eb AS go
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY api/ api/
COPY internal/ internal/
COPY cmd/ cmd/
ARG SERVICE=cax
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags='-s -w -buildid=' -o /service ./cmd/${SERVICE}

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG CAX_PROJECT
ARG CAX_RUN_ID
LABEL org.cax.local.project="${CAX_PROJECT}" org.cax.local.run="${CAX_RUN_ID}" org.cax.local.build="source-multistage"
WORKDIR /app
COPY --from=go /service /app/service
COPY --from=web /build/web/dist /app/web/dist
COPY --from=reviewer-web /build/agency-web/dist /app/agency-web/dist
USER 65532:65532
ENTRYPOINT ["/app/service"]
