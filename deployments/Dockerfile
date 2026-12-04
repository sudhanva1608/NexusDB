ARG GO_VERSION=1.27.4
FROM golang:${GO_VERSION}-bookworm AS source
WORKDIR /src
COPY go.mod ./
COPY cmd/ cmd/
COPY internal/ internal/

FROM source AS race
RUN go test -race -p 1 -timeout=420s ./...

FROM source AS verify
RUN go vet ./...
RUN go test -count=1 -p 1 -timeout=420s ./...
RUN go test ./internal/parser -run=^$ -fuzz=FuzzParse -fuzztime=15s -parallel=2
RUN go test ./internal/raft -run=^$ -fuzz=FuzzDecodeLog -fuzztime=15s -parallel=2

FROM source AS build
RUN CGO_ENABLED=0 go build -trimpath -o /bin/nexusdb ./cmd/nexusdb && CGO_ENABLED=0 go build -trimpath -o /bin/nexus-cli ./cmd/nexus-cli
RUN mkdir -p /data && chown 65532:65532 /data

FROM scratch AS node
COPY --from=build /bin/nexusdb /bin/nexusdb
COPY --from=build /bin/nexus-cli /bin/nexus-cli
COPY --from=build --chown=65532:65532 /data /data
USER 65532:65532
ENTRYPOINT ["/bin/nexusdb"]

FROM node:24-alpine AS web
WORKDIR /web
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
ENV VITE_NODE_API=/api
RUN npm run build

FROM source AS gateway
RUN CGO_ENABLED=0 go build -trimpath -o /bin/nexus-studio ./cmd/nexus-studio

FROM scratch AS studio
COPY --from=gateway /bin/nexus-studio /bin/nexus-studio
COPY --from=build /bin/nexus-cli /bin/nexus-cli
COPY --from=web /web/dist /web
USER 65532:65532
ENTRYPOINT ["/bin/nexus-studio","-listen",":5174","-assets","/web"]
