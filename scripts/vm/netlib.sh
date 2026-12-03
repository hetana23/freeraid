# Helpers for the network VM tests (sourced after vmlib.sh).
at() { # <ip> <method> <path> [json]: print "HTTP <code> <body>" (HTTPS, any certificate)
	local call="\$c.DownloadString('https://$1$3')"
	[ "$2" != GET ] && call="\$c.UploadString('https://$1$3','$2','${4:-}')"
	vps "$(FR_SCHEME=https tlsok)\$c=New-Object Net.WebClient; \$c.Encoding=[Text.Encoding]::UTF8; \$c.Headers.Add('Content-Type','application/json'); try { \$o=$call; 'HTTP 200 ' + \$o } catch { \$r=\$_.Exception.InnerException.Response; if (\$r) { 'HTTP ' + [int]\$r.StatusCode + ' ' + (New-Object IO.StreamReader(\$r.GetResponseStream())).ReadToEnd() } else { 'NO ANSWER' } }"
}
status() { at "$1" GET /api/v1/system/network | sed 's/^HTTP 200 //' | python3 -c "
import sys,json
try: s=json.load(sys.stdin)
except Exception: print('  (no status)'); sys.exit()
for l in s['links']: print('  ', l['name'], l['mac'], l['addrs'], 'gw', l['gateway'], '| saved', l['config']['mode'], l['config'].get('address') or '', l['config'].get('dns'))
print('   dns', s['dns'], '| pending' if s.get('pending') else '')"; }
pending_token() { python3 -c "import sys,json; t=sys.stdin.read(); print(json.loads(t.split(' ',2)[2])['token'] if t.startswith('HTTP 20') and 'token' in t else '')"; }
# browser <path> <out.png> [js...]: the real UI in Chrome on the Windows host.
browser() {
	local path=$1 out=$2 steps="" s; shift 2
	for s in "$@"; do steps+="'${s//\'/\'\'}',"; done
	vm_sync_scripts
	vps "& '$FR_WIN_DIR\\Invoke-Browser.ps1' -Url 'https://$IP$path' -Out '$FR_WIN_DIR\\page.png' ${steps:+-Steps ${steps%,}}"
	mkdir -p "$(dirname "$out")" && cp "$FR_WSL_DIR/page.png" "$out" && echo "   page: $out"
}
