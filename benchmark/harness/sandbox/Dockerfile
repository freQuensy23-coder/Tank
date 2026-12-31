FROM tankgo-agent-sandbox-test:latest

USER root
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends libfaketime >/dev/null && rm -rf /var/lib/apt/lists/*
COPY egress-root-ca.crt /usr/local/share/ca-certificates/egress-root-ca.crt
RUN update-ca-certificates

# Also install into Playwright/Chromium NSS DB if certutil is available
RUN if command -v certutil >/dev/null 2>&1; then \
      mkdir -p /home/user/.pki/nssdb && \
      certutil -d sql:/home/user/.pki/nssdb -N --empty-password || true && \
      certutil -d sql:/home/user/.pki/nssdb -A -t "C,," -n "Egress Root CA" -i /usr/local/share/ca-certificates/egress-root-ca.crt && \
      chown -R 1000:1000 /home/user/.pki; \
    fi

ENV HTTP_PROXY=http://egress-gw:3128 \
    HTTPS_PROXY=http://egress-gw:3128 \
    http_proxy=http://egress-gw:3128 \
    https_proxy=http://egress-gw:3128 \
    NO_PROXY=postgres,clickhouse,localhost,127.0.0.1 \
    no_proxy=postgres,clickhouse,localhost,127.0.0.1 \
    SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt \
    REQUESTS_CA_BUNDLE=/etc/ssl/certs/ca-certificates.crt \
    CURL_CA_BUNDLE=/etc/ssl/certs/ca-certificates.crt \
    NODE_EXTRA_CA_CERTS=/etc/ssl/certs/ca-certificates.crt

USER 1000
