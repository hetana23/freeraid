# Helpers to drive the Hyper-V test VM from WSL — source this file.
#
#   source scripts/vm/vmlib.sh
#   con 'uname -a' 'findmnt /'       # log in on the serial console, run commands
#   api /api/v1/array                # GET from the VM's openraidd (via Windows)
#   apipost /api/v1/storage/sync '{}'
#   push_file local.yaml /boot/config/openraid.yaml
#
# The VM is only reachable from Windows (Hyper-V "Default Switch"), so
# everything goes through powershell.exe. The PowerShell scripts in
# scripts/hyperv/ must be copied to $FR_WIN_DIR first (vm_sync_scripts).
# Development images only: the console login is root/openraid (FR_CON_PW=freeraid
# for an image from before the rename).

FR_VM=${FR_VM:-freeraid-dev}
FR_WIN_DIR=${FR_WIN_DIR:-C:\\freeraid-dev}
FR_WSL_DIR=${FR_WSL_DIR:-/mnt/c/freeraid-dev}
FR_REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)

# vps <powershell>: run PowerShell, strip CRs and terminal escapes.
vps() {
	(cd "$FR_WSL_DIR" && powershell.exe -NoProfile -ExecutionPolicy Bypass -Command \
		"[Console]::OutputEncoding=[Text.Encoding]::UTF8; $1" 2>&1) |
		tr -d '\r' | sed 's/\x1b\[[0-9;?]*[A-Za-z]//g; s/\x1b\][^\a]*\a//g' | { grep -av '^\s*$' || true; }
}

vm_sync_scripts() { mkdir -p "$FR_WSL_DIR" && cp "$FR_REPO"/scripts/hyperv/*.ps1 "$FR_WSL_DIR"/; }

# con <cmd>...: run commands on the serial console, one marker-terminated block each.
con() {
	local args="" c
	for c in "$@"; do args+="'${c//\'/\'\'}',"; done
	vps "& '$FR_WIN_DIR\\Invoke-OpenraidConsole.ps1' -Name $FR_VM -Password '${FR_CON_PW:-openraid}' -MaxSeconds 280 -WaitSeconds 60 -Commands ${args%,}" | grep -v '^#$'
}

vmip() { vps "(Get-VMNetworkAdapter $FR_VM).IPAddresses[0]"; }

# FR_SCHEME=https talks to the VM over HTTPS (its self-signed certificate is
# accepted — test helper only). Default http.
vmbase() {
	local scheme=${FR_SCHEME:-http}
	echo "$scheme://$(vmip)"
}
tlsok() { [ "${FR_SCHEME:-http}" = https ] && echo '[Net.ServicePointManager]::ServerCertificateValidationCallback={$true}; [Net.ServicePointManager]::SecurityProtocol=[Net.SecurityProtocolType]::Tls12;'; }

# api <path>: GET JSON. Uses .NET's UTF-8 decoding (Invoke-WebRequest in
# Windows PowerShell 5.1 mis-decodes non-ASCII as Latin-1).
api() {
	vps "$(tlsok)\$c=New-Object Net.WebClient; \$c.Encoding=[Text.Encoding]::UTF8; \$c.DownloadString('$(vmbase)$1')"
}

# apipost <path> [json]: POST, prints the status code.
apipost() {
	vps "$(tlsok)\$r=Invoke-WebRequest -Method Post -Uri '$(vmbase)$1' -Body '${2:-{\}}' -ContentType 'application/json' -UseBasicParsing; \$r.StatusCode"
}

# push_file <local> <remote>: copy a small file over the console in base64
# chunks (the VM has no shared folder) and compare checksums.
push_file() {
	local b64 cmds=() i=0 op
	b64=$(base64 -w0 "$1")
	while [ $i -lt ${#b64} ]; do
		op='>>'; [ $i -eq 0 ] && op='>'
		cmds+=("printf %s '${b64:$i:1500}' $op /root/.push.b64")
		i=$((i + 1500))
	done
	cmds+=("base64 -d /root/.push.b64 > $2 && rm /root/.push.b64 && sha256sum $2 | cut -d' ' -f1")
	local remote
	remote=$(con "${cmds[@]}" | tail -1)
	if [ "$remote" = "$(sha256sum "$1" | cut -d' ' -f1)" ]; then echo "pushed $2"; else echo "PUSH FAILED: $2" >&2; return 1; fi
}

# pull_file <remote> <local>: copy a file from the VM byte-exactly. The
# serial console mangles non-ASCII text (a Korean share comment once came
# back as replacement characters and broke the config), so go through base64.
pull_file() {
	con "base64 -w0 $1; echo" | grep -v '^###' | tr -d '\r\n ' | base64 -d > "$2"
}

# vm_update_boot: replace only the boot disk with dist/openraid-usb.vhdx and boot.
vm_update_boot() {
	cp "$FR_REPO/dist/openraid-usb.vhdx" "$FR_WSL_DIR"/ && vm_sync_scripts &&
		vps "& '$FR_WIN_DIR\\Update-OpenraidBoot.ps1' -Name $FR_VM -BootVhdx '$FR_WIN_DIR\\openraid-usb.vhdx' -Start; Start-Sleep 50"
}

# apijson <path> <json>: POST and print the response body; on HTTP errors
# print "HTTP <code> <body>" instead of failing.
apijson() {
	vps "$(tlsok)\$c=New-Object Net.WebClient; \$c.Encoding=[Text.Encoding]::UTF8; \$c.Headers.Add('Content-Type','application/json'); try { \$c.UploadString('$(vmbase)$1','${2:-{\}}') } catch { \$r=\$_.Exception.InnerException.Response; 'HTTP ' + [int]\$r.StatusCode + ' ' + (New-Object IO.StreamReader(\$r.GetResponseStream())).ReadToEnd() }"
}

# vm_wait_job: wait until no job is running; print the latest job.
vm_wait_job() {
	local i out
	for i in $(seq 1 90); do
		out=$(api /api/v1/jobs | python3 -c "import sys,json; l=json.load(sys.stdin); j=l[0] if l else {}; print(j.get('state','none'), j.get('kind',''), j.get('error') or '', ' | '.join(j.get('reasons') or []))")
		case $out in running*) sleep 2 ;; *) echo "  job: $out"; return ;; esac
	done
	echo "  job: timeout"
}

# json_get <field>: read one top-level field of JSON on stdin.
json_get() { python3 -c "import sys,json; print(json.load(sys.stdin).get('$1',''))"; }
