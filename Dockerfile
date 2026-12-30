# Weekly research digest powered by your Zotero library.
# Copyright (C) 2026  Andreas Sagen
#
# This program is free software: you can redistribute it and/or modify
# it under the terms of the GNU Affero General Public License as published
# by the Free Software Foundation, either version 3 of the License, or
# (at your option) any later version.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
# GNU Affero General Public License for more details.
#
# You should have received a copy of the GNU Affero General Public License
# along with this program.  If not, see <https://www.gnu.org/licenses/>.

FROM golang:1.26-alpine AS builder
ARG BUILD_TAGS=""
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY go ./go
RUN if [ -n "$BUILD_TAGS" ]; then \
      CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags "$BUILD_TAGS" -trimpath -ldflags="-s -w" -o /zotero-arxiv-daily ./go/cmd/zotero-arxiv-daily; \
    else \
      CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /zotero-arxiv-daily ./go/cmd/zotero-arxiv-daily; \
    fi

FROM scratch
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /zotero-arxiv-daily /zotero-arxiv-daily
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/zotero-arxiv-daily"]
