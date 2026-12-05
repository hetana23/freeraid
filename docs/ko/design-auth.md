# 웹 UI 로그인

- 상태: **구현됨** (2026-11-23, VM 에서 Windows 호스트를 LAN 클라이언트로 확인: 로그인 전 401, 첫 설정·재설정 거부, 데몬 재시작 후 세션 유지, 5회 실패 후 429, 로그아웃, 다른 사이트 요청 403, NAS 자신의 CLI 는 로그인 없이 동작)
- 관련: [design-os-image.md](design-os-image.md) §4 (설정은 부팅 USB), [design-shares.md](design-shares.md) (공유 사용자는 별개)

## 1. 목표

다른 PC 에서 웹 UI 로 NAS 를 관리한다. 지금까지는 로그인이 없어 변경을 NAS 자신에서만 받았고, 모니터 없는 실제 NAS 에서는 설정을 바꿀 길이 없었다.

## 2. 결정

| 항목 | 결정 | 이유 |
|---|---|---|
| 계정 | **관리자 1명, 아이디 + 비밀번호** (아이디 기본값 `admin`, 첫 설정에서 바꿀 수 있음) | 가정용 NAS. 공유 폴더 사용자(SMB)와는 분리 — 공유 사용자에게 관리 권한을 주지 않는다. 아이디는 SSH 용 리눅스 계정 이름도 되므로 기존 계정·공유 사용자 이름과 겹치면 거부 |
| 첫 비밀번호 | 비밀번호가 없으면 처음 접속한 사람이 정한다. **사설망·루프백 주소에서만** | Unraid·Synology 와 같은 방식. 콘솔 토큰 입력 같은 전문 지식이 필요 없다. 인터넷에 노출된 상태에서 남이 먼저 차지하는 것은 막는다 |
| 저장 | `/boot/config/admin.hash` — `user=`, `password=` (argon2id 64 MiB, t=3, p=2, 솔트 16바이트), `recovery=` (복구 키의 argon2id) | 평문·가역 저장 없음. 메인 설정 파일과 분리해 설정을 남에게 보여줘도 해시가 따라가지 않게 |
| 세션 | 서명된 쿠키 (만료 시각 + 난수, HMAC-SHA256). 키는 `/boot/config/session.key` | 디스크 추가 등으로 데몬이 재시작해도(종료 코드 75) 로그인이 유지된다. 서버에 세션 목록이 필요 없다 |
| 세션 수명 | 7일 | 가정용. 짧으면 매번 로그인해야 해서 비밀번호를 약하게 만든다 |
| 로그아웃 | 쿠키 삭제 + 그 세션의 난수를 메모리 폐기 목록에 (만료까지) | 재시작하면 폐기 목록은 사라진다 — 탈취된 쿠키 대책은 비밀번호 변경 |
| 비밀번호 변경 | 현재 비밀번호 필요. 키를 바꿔 **모든 세션 종료**, 바꾼 기기만 새 쿠키 | 잃어버린 기기·공유 PC 의 로그인을 한 번에 끊는 방법 |
| 쿠키 속성 | `HttpOnly`, `SameSite=Strict`, HTTPS 면 `Secure` | 스크립트 탈취·다른 사이트에서의 요청 차단 |
| CSRF | 위 SameSite + 쓰기 요청의 `Origin` 이 접속 주소와 다르면 거부 | |
| 무차별 대입 | IP 별로 5번 틀리면 30초, 이후 두 배씩 최대 15분 | 맞는 비밀번호도 대기 시간 중에는 거부 |
| 이 기기(루프백) | 로그인 없이 허용 | CLI(`freeraid status`)와 NAS 에 직접 연결한 화면. 이미 root 권한이 있는 위치 |
| 테스트 VM | `server.allow_remote_changes: true` 면 모두 허용 (기존 그대로) | VM 테스트 스크립트용. 실제 설치에서는 쓰지 않음 |
| 비밀번호 분실 | **복구 키**: 계정을 만들 때 20자 키(`XXXXX-XXXXX-XXXXX-XXXXX`, 헷갈리는 글자 0/O·1/I/L 제외, 약 99비트)를 한 번 보여주고 저장 확인을 받는다. 로그인 화면의 작은 "비밀번호를 잊었어요" → 아이디 + 복구 키 + 새 비밀번호. 쓰면 그 키는 버리고 새 키를 발급(다시 한 번 보여줌), 모든 세션 종료. 시스템 화면에서 현재 비밀번호로 키를 새로 받을 수 있음 | 원래 비밀번호는 해시라 "찾기" 는 불가능 — 재설정만. 다른 장비·전문 지식 없이 화면 안에서 끝난다. 입력은 소문자·공백·대시 없음도 받아준다 |
| 복구 키도 없으면 | 최후 수단: 부팅 USB 를 다른 PC 에 꽂아 `config/admin.hash` 삭제 → 다시 첫 설정 (복구 화면의 접힌 안내에만) | 물리적 접근 = 소유자 |

## 3. API

| 요청 | 로그인 필요 | 설명 |
|---|---|---|
| `GET /api/v1/auth/status` | ✗ | `{enabled, setupRequired, loggedIn, trusted}` |
| `POST /api/v1/auth/setup` `{username, password}` | ✗ | 계정이 없을 때만, 사설망에서만. 성공하면 로그인 상태 + `{recoveryKey}` (한 번만) |
| `POST /api/v1/auth/login` `{username, password}` | ✗ | 401 틀림(아이디·비밀번호 구분 안 함), 429 대기 (`Retry-After`) |
| `POST /api/v1/auth/recover` `{username, recoveryKey, newPassword}` | ✗ | 로그인과 같은 횟수 제한. 성공하면 로그인 + 새 `{recoveryKey}` |
| `POST /api/v1/auth/recovery-key` `{password}` | ✓ | 복구 키 새로 받기 |
| `POST /api/v1/auth/logout` | ✗ | |
| `POST /api/v1/auth/password` `{current, new}` | ✓ | |
| 그 밖의 `/api/` | ✓ | 없으면 401 → 웹 UI 가 로그인 화면으로 |

`GET /api/v1/health` 와 정적 웹 파일은 로그인 없이 열린다.

## 4. 콘솔과 root

- 배포 이미지에는 root 비밀번호가 없다 (`/etc/shadow` 에 `root:*`, 로그인 불가). 콘솔(`/etc/issue`)에는 웹 UI 주소(`\4` = 현재 IPv4)와 비밀번호 분실 시 방법만 보인다
- 개발 이미지(`make image-dev`, mkosi 프로필 `dev`)만 콘솔 로그인 `root / freeraid` — VM 테스트 스크립트가 시리얼 콘솔로 로그인하기 위함. 콘솔에 "DEVELOPMENT IMAGE" 표시

## 5. SSH

**관리자 비밀번호로 SSH (선택, 기본 꺼짐):** 관리자 계정을 만들거나 비밀번호를 바꾸거나 복구할 때마다 같은 이름의 리눅스 계정(`/bin/bash`, `sudo` 그룹)에 같은 비밀번호를 `chpasswd` 로 넣는다 (stdin 으로만). 시스템이 만든 해시만 `/boot/config/ssh/admin.shadow` 에 보관했다가 부팅 때 계정을 다시 만든다 (RAM OS). SSH 카드의 "관리자 비밀번호로 SSH 허용" 을 켜면 `sshd_config.d/20-freeraid-password.conf` 에 `Match User <관리자> Address <사설망>` + `PasswordAuthentication yes` 를 쓴다 — 관리자만, 같은 내부망에서만. root 는 여전히 공개키로만. 관리 명령은 `sudo` (같은 비밀번호). 이 계정으로 NAS 콘솔에도 로그인할 수 있다 (물리적 접근).


- 기본 꺼짐. 시스템 화면에서 공개키를 넣고 켠다. 키 없이 켜기는 거부
- `PermitRootLogin prohibit-password`, `PasswordAuthentication no` — 비밀번호 로그인은 어떤 경우에도 불가
- 키는 `/boot/config/ssh/authorized_keys` (0600), 켜짐 여부는 `freeraid.yaml` 의 `ssh.enabled`. 부팅마다 freeraidd 가 맞춰서 켜거나 끈다. 호스트 키는 USB 에 보관돼 재부팅·업데이트 후에도 같다
- 키 줄 앞의 옵션(`command=`, `from=` …)은 받지 않는다 — 잘못 쓰기 쉽고 가정용에는 필요 없음
- 개발 환경(설치되지 않은 PC)에서는 SSH 를 건드리지 않는다 — 개발자 PC 의 sshd 를 끄지 않도록

## 6. HTTPS 와 방화벽

**HTTPS:** 설치본의 기본 설정(`tls_listen: ":443"`)으로 켜진다. 자체 서명 인증서(ECDSA P-256)를 첫 부팅 때 `/boot/config/tls/` 에 만들고(키 0600), 이름(호스트 이름, `<이름>.local`, localhost)과 주소가 안 맞거나 만료 30일 전이면 새로 만든다 — 시작할 때와 10분마다 확인(DHCP 주소가 늦게 오는 경우). 유효 기간은 Apple 기기가 받아들이는 825일. 다른 PC 의 HTTP 요청은 HTTPS 로 308 리다이렉트, NAS 자신(CLI)과 `/api/v1/health` 는 HTTP 그대로. HTTPS 면 세션 쿠키에 `Secure`. 공인 인증서가 아니라 브라우저가 처음에 경고하므로, 시스템 화면에 **인증서 지문** 을 보여줘 브라우저의 지문과 비교할 수 있게 한다. HSTS 는 쓰지 않는다 (자체 서명 인증서를 바꿀 때 접속이 막힐 수 있음).

**방화벽 (nftables):** 설치본에서 freeraidd 가 시작할 때 `inet freeraid` 테이블 하나를 한 트랜잭션으로 교체한다. 들어오는 연결 기본 거부, 허용: 루프백, 이미 맺어진 연결, IPv6 필수 ICMPv6, DHCP 응답, 그리고 **사설망(10/8, 172.16/12, 192.168/16, 169.254/16, fc00::/7, fe80::/10)에서만** SSH 22·HTTP 80·HTTPS 443·SMB 445·WS-Discovery 3702/5357·mDNS 5353·LLMNR 5355·ping. 나가는 연결은 제한하지 않는다. 공인 주소를 쓰는 LAN 은 `server.firewall_allow` 로 범위를 바꾸고, `server.firewall: off` 로 끌 수 있다 (USB 설정 파일). 각 서비스도 스스로 LAN 만 받으므로(Samba hosts allow, sshd Match Address) 방화벽은 두 번째 방어선이다. Docker·VM 이 생기면 forward 규칙을 추가한다.

## 7. 로그인 기록과 보관하는 로그

- 로그인 성공·실패를 **시스템 → 보안**에 보여 준다 (관리 화면, 복구 키, SSH). 아이디는 남기지 않는다 — 비밀번호를 아이디 칸에 치는 실수가 있다. 같은 주소의 연속 실패는 한 줄로 합치고, 5번째에 알림을 보낸다. 공유 폴더(SMB) 로그인은 기록하지 않는다
- 시스템 로그는 RAM 에 있다. **경고와 오류만** 어레이의 `system/system.log` 에 보관한다 (2 MB 씩 2개). 오류는 1분 안에, 경고만 있으면 최대 6시간 모아서 쓴다 — 디스크를 깨우지 않기 위해

## 8. 나중에

- 사용자 인증서 올리기 (자기 도메인·Let's Encrypt)
- 콘솔(모니터)에 접속 주소와 "비밀번호 미설정" 안내 표시
- 여러 관리자, 2단계 인증 — 수요가 생기면
