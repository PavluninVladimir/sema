FROM golang:1.26.8-alpine3.24 AS fixture
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go test -c -o /ui-audit-server ./internal/api

FROM mcr.microsoft.com/playwright:v1.64.1-noble
WORKDIR /audit
RUN mkdir -p /data
ENV SEMA_CAPTURE_STORAGE=isolated
COPY tools/ui-audit/package.json tools/ui-audit/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY tools/ui-audit/*.cjs ./
COPY tools/ui-audit/run.sh tools/ui-audit/screens.json ./
COPY --from=fixture /ui-audit-server /usr/local/bin/ui-audit-server
ENV SEMA_AUDIT_SERVER_COMMAND="ui-audit-server -test.run=^TestBrowserUIAuditStand$ -test.v -test.timeout=1h" \
    SEMA_AUDIT_REPORT_DIR=/reports/playwright-report \
    SEMA_AUDIT_TEST_OUTPUT=/reports/test-results
ENTRYPOINT ["/bin/sh", "/audit/run.sh"]
CMD ["test"]
