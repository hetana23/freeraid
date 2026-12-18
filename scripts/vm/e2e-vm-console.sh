#!/usr/bin/env bash
# VM test of the VM screen in its own window or tab: a small Alpine VM in the
# Hyper-V test VM, then ui-console.mjs with the local web/build.
# dist/iso/alpine-virt-*.iso must be there; run `npm run build` in web/ first.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
ISO=$(ls dist/iso/alpine-virt-*.iso 2>/dev/null | tail -1)
[ -n "$ISO" ] || { echo "FAIL: no Alpine ISO in dist/iso"; exit 1; }
IP=$(vmip | tr -d '\r')
cp "$ISO" "$FR_WSL_DIR/alpine.iso"
vps "$(FR_SCHEME=https tlsok)\$c=New-Object Net.WebClient; \$c.UploadFile('https://$IP/api/v1/isos/alpine.iso','PUT','$FR_WIN_DIR\\alpine.iso') | Out-Null; 'uploaded'"
# a VM left over from an earlier run
at "$IP" POST '/api/v1/vms/con/stop?force=1' >/dev/null; at "$IP" DELETE '/api/v1/vms/con?disk=1' >/dev/null
at "$IP" POST /api/v1/vms '{"name":"con","os":"linux","cpus":1,"memoryMB":512,"diskGB":1,"iso":"alpine.iso"}' | cut -c1-200; echo
at "$IP" POST /api/v1/vms/con/start | cut -c1-200; echo
sleep 20
rm -rf "$FR_WSL_DIR/webbuild" && cp -r web/build "$FR_WSL_DIR/webbuild"
cp scripts/vm/ui-console.mjs "$FR_WSL_DIR/"
vps "node '$FR_WIN_DIR\\ui-console.mjs' $IP '$FR_WIN_DIR\\ui' '$FR_WIN_DIR\\webbuild' con"
mkdir -p dist/ui-shots && cp "$FR_WSL_DIR"/ui/console-*.png dist/ui-shots/
at "$IP" POST '/api/v1/vms/con/stop?force=1' | cut -c1-100; echo
sleep 3
at "$IP" DELETE '/api/v1/vms/con?disk=1' | cut -c1-100; echo
at "$IP" DELETE /api/v1/isos/alpine.iso | cut -c1-40; echo
