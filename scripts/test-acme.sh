#!/usr/bin/env bash
# Get a certificate from Pebble, Let's Encrypt's test server, on this machine
# only (everything listens on 127.0.0.1; temporary files are removed).
set -euo pipefail
cd "$(dirname "$0")/.."
B=$(mktemp -d)
PIDS=()
trap 'kill "${PIDS[@]}" 2>/dev/null || true; rm -rf "$B"' EXIT
V=v2.8.0
GOBIN=$B go install "github.com/letsencrypt/pebble/v2/cmd/pebble@$V" "github.com/letsencrypt/pebble/v2/cmd/pebble-challtestsrv@$V"
# Pebble's own HTTPS certificate; the test trusts exactly this one.
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=localhost -addext subjectAltName=DNS:localhost \
	-keyout "$B/key.pem" -out "$B/cert.pem" 2>/dev/null
cat > "$B/pebble.json" <<EOF
{"pebble": {"listenAddress": "127.0.0.1:14000", "managementListenAddress": "127.0.0.1:15000",
 "certificate": "$B/cert.pem", "privateKey": "$B/key.pem", "httpPort": 5002, "tlsPort": 5001}}
EOF
"$B/pebble-challtestsrv" -http01 "" -https01 "" -tlsalpn01 "" -doh "" -dns01 127.0.0.1:8053 -management 127.0.0.1:8055 >"$B/dns.log" 2>&1 &
PIDS+=($!)
"$B/pebble" -config "$B/pebble.json" -dnsserver 127.0.0.1:8053 >"$B/pebble.log" 2>&1 &
PIDS+=($!)
sleep 2
PEBBLE=https://localhost:14000/dir PEBBLE_CA=$B/cert.pem PEBBLE_DNS=http://127.0.0.1:8055 \
	go test -count=1 -run Pebble -v ./internal/domain || { tail -20 "$B/pebble.log" "$B/dns.log"; exit 1; }
