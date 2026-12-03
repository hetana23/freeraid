#!/usr/bin/env bash
# VM test of the domain card's API. No outside service is asked: the VM may
# not open HTTPS connections (checked first), and the "issued" certificate is
# made here. Getting a
# certificate is tested by scripts/test-acme.sh.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pull_file /boot/config/freeraid.yaml "$T/array.yaml"
grep -q 'backend: snapraid' "$T/array.yaml" || { echo "FAIL: no array config"; exit 1; }
if [ "${SKIP_BUILD:-0}" != 1 ]; then
	make image-dev >"$T/build.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; tail -5 "$T/build.log"; exit 1; }
	vm_update_boot
	push_file "$T/array.yaml" /boot/config/freeraid.yaml
fi
con 'ls /etc/ssl/certs/ca-certificates.crt' | tail -1
con 'nft add table inet e2e; nft "add chain inet e2e out { type filter hook output priority 0; }"; nft add rule inet e2e out tcp dport 443 reject' >/dev/null
con 'nft list table inet e2e; if timeout 8 bash -c "exec 3<>/dev/tcp/www.duckdns.org/443"; then echo net=open; else echo net=blocked; fi' > "$T/net"
grep -q '^net=blocked' "$T/net" && grep -q 'dport 443 reject' "$T/net" || { echo "FAIL: outside services are not blocked"; cat "$T/net"; exit 1; }
echo "outside services blocked"
con 'systemctl restart freeraidd; sleep 20; echo ok' >/dev/null
IP=$(vmip | tr -d '\r')
d() { at "$IP" "$1" /api/v1/system/domain "${2:-}"; echo; }
crt() { at "$IP" GET /api/v1/system/tls | grep -o '"custom":[a-z]*\|"managed":[a-z]*\|"issuer":"[^"]*"' | tr '\n' ' '; echo; }
echo "-- not set up"; d GET; crt
echo "-- refused: terms, name"
d PUT '{"provider":"duckdns","domain":"mynas","token":"sekret-token"}'
d PUT '{"provider":"duckdns","domain":"nas.example.com","token":"sekret-token","acceptTerms":true}'
echo "-- service not reachable: an error, nothing kept, no token anywhere"
d PUT '{"provider":"duckdns","domain":"mynas","token":"sekret-token","acceptTerms":true}'
sleep 5; d GET
con 'echo "token in log: $(journalctl -b -u freeraidd | grep -c sekret-token)"; echo "files: $(ls /boot/config/tls | tr "\n" " ")"' | grep '^token\|^files'
echo "-- a domain certificate in use"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 80 -subj /CN=mynas.duckdns.org \
	-addext subjectAltName=DNS:mynas.duckdns.org -keyout "$T/k.pem" -out "$T/c.pem" 2>/dev/null
printf 'provider: duckdns\ndomain: mynas.duckdns.org\ntoken: sekret-token\n' > "$T/d.yaml"
push_file "$T/c.pem" /boot/config/tls/custom-cert.pem
push_file "$T/k.pem" /boot/config/tls/custom-key.pem
push_file "$T/d.yaml" /boot/config/tls/domain.yaml
con 'systemctl restart freeraidd; sleep 20; echo ok' >/dev/null
d GET; crt
echo "-- disconnect: self-signed again"
d DELETE; crt
con 'echo "files: $(ls /boot/config/tls | tr "\n" " ")"; echo "token in log: $(journalctl -b -u freeraidd | grep -c sekret-token)"; nft delete table inet e2e; rm -f /boot/config/tls/acme-account.pem' | grep '^token\|^files'
echo done
