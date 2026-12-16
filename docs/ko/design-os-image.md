# 설계: OS 이미지와 RAM 부팅

- 상태: **승인됨** (2026-11-20, Q1–Q6 제안안 채택) · Q7 결정 (2026-11-22, 커널 외 패치는 재부팅 없이 적용) · Q8 은 **검토 대기**
- 대상 로드맵: Phase 2 — bootable USB image, A/B updates
- 관련 문서: [design-snapraid-backend.md](design-snapraid-backend.md), [../ARCHITECTURE.md](../ARCHITECTURE.md)

---

## 1. 목표

1. **USB 메모리로 부팅해 OS 전체를 RAM에서 실행** 한다. 내부 디스크는 전부 데이터용으로 남는다.
2. USB에는 **OS 이미지와 설정만** 둔다. 평소에는 USB에 거의 쓰지 않는다.
3. 재부팅하면 OS는 항상 **이미지 그대로의 깨끗한 상태** 로 돌아온다. 사용자의 상태는 설정 파일과 데이터 디스크에만 남는다.
4. 업데이트는 **이미지 파일 교체** 이고, 실패하면 **이전 이미지로 자동 복귀** 한다 (A/B).
5. 이미지는 **재현 가능하게** 빌드한다 (같은 소스 → 같은 결과).
6. **가볍고 빠르게.** 이미지 크기·RAM 사용·부팅 시간을 기능 추가의 기준으로 삼는다. 패키지는 쓰는 기능에 필요한 것만 넣고, 서비스는 그 기능을 쓸 때만 켠다 (SMB 는 공유가 있을 때, SSH 는 켰을 때). 데몬은 정적 바이너리 하나, 웹 UI 는 정적 파일. 디스크를 깨우는 작업(SMART, SnapRAID status)은 캐시해 화면 갱신이 디스크를 깨우거나 기다리게 하지 않는다. 실제 하드웨어에서 크기·RAM·부팅 시간을 측정해 기준을 정한다 (로드맵).

### 하지 않는 것
- 내부 디스크에 OS 설치 (나중에 필요하면 별도 설계)
- ARM 지원 (x86-64 우선)

---

## 2. USB 구성

USB 전체를 **FAT32 파티션 하나** (라벨 `FREERAID`)로 쓴다. Windows/macOS에서 꽂아도 바로 열려서, 설정 백업·복구나 이미지 교체를 OS 없이도 할 수 있다.

```
FREERAID (FAT32)
├─ EFI/BOOT/BOOTX64.EFI          systemd-boot
├─ loader/
│  ├─ loader.conf                기본 항목, 대기 시간
│  └─ entries/
│     ├─ freeraid-a+3.conf       A 슬롯 (남은 부팅 시도 3회)
│     └─ freeraid-b.conf         B 슬롯
├─ images/
│  ├─ a/  vmlinuz  initrd.img  rootfs.squashfs  VERSION  SHA256SUMS
│  └─ b/  (이전 또는 다음 버전)
└─ config/
   ├─ freeraid.yaml              시스템 설정 원본
   ├─ freeraid.yaml.bak          직전 버전 (쓰기 실패 대비)
   ├─ network.yaml
   ├─ users.yaml                 비밀번호는 해시만
   ├─ ssh/                       SSH 호스트 키
   ├─ tls/                       웹 UI 인증서
   └─ machine-id
```

| 결정 | 선택 | 이유 |
|---|---|---|
| 파일시스템 | FAT32 | 어느 OS에서나 읽고 쓸 수 있음. squashfs 는 4GB 제한보다 훨씬 작음 |
| 부트로더 | systemd-boot (UEFI) | 설정이 단순하고, **부팅 시도 횟수 기반 자동 롤백** 을 기본 지원 |
| 이미지 슬롯 | A/B 두 개 | 업데이트 중 실패해도 부팅 가능한 이미지가 항상 하나 남음 |
| USB 용량 | 최소 4GB, 권장 8~32GB | 이미지 2벌 + 설정. 너무 큰 USB는 불필요 |

---

## 3. 부팅 순서

```
펌웨어(UEFI)
 └▶ systemd-boot: 기본 항목(A 또는 B) 선택, 시도 횟수 1 감소
     └▶ 커널 + initrd
         ├ 라벨 FREERAID 인 USB 찾기
         ├ images/<slot>/rootfs.squashfs 를 RAM(tmpfs)으로 복사   ← toram
         ├ squashfs(읽기 전용) + tmpfs(쓰기) 를 overlayfs 로 합쳐 / 구성
         └ switch_root
             └▶ systemd
                 1. freeraid-boot-config   USB 를 /boot 에 마운트, config/ 확인
                 2. freeraid-persist       ssh 키, machine-id, 인증서를 config/ 에서 복원
                 3. network                network.yaml 적용
                 4. freeraidd              API + 웹 UI 시작 (어레이 없이도 접속 가능)
                 5. array (자동 시작 설정 시)  디스크 마운트 → mergerfs 풀
                 6. docker                 ◀ 어레이(또는 캐시 풀)가 올라온 뒤에만
                 7. libvirt / VM           ◀ 마찬가지
                 8. 부팅 성공 표시          systemd-bless-boot (§6)
```

### initrd 구현
**Debian `live-boot` 를 사용** 한다. squashfs + overlayfs + `toram` + 라벨로 매체 찾기를 이미 지원하고 오래 검증됐다. 커널 인자는 다음과 같다.

```
boot=live toram=rootfs.squashfs live-media=/dev/disk/by-label/FREERAID live-media-path=/images/a quiet
```

직접 만든 initrd(dracut 모듈 등)는 live-boot 로 부족한 점이 확인될 때 다시 검토한다.

### `toram=rootfs.squashfs` — 파일 하나만

값 없이 `toram` 만 쓰면 live-boot 이 **USB 전체**를 RAM 에 복사한다: 커널·initrd(54 MB)와, 업데이트 뒤에는 쓰지 않는 다른 슬롯까지(약 340 MB 더). 파일 이름을 주면 그것만 올린다. 예전 항목은 업데이트할 때 자동으로 바뀐다.

### `toram` 이후 USB
OS 는 RAM에서 돌기 때문에 USB를 빼도 시스템은 계속 동작한다. 다만 설정을 저장할 수 없으므로, freeraidd 가 `/boot` 접근 실패를 감지하면 **헤더에 Error 배지와 "부팅 USB 없음" 알림** 을 띄우고 설정 변경을 막는다.

---

## 4. 무엇이 어디에 저장되나

| 데이터 | 위치 | 재부팅 후 | 비고 |
|---|---|---|---|
| OS 파일 (`/usr`, 기본 `/etc`) | RAM (squashfs) | 이미지 그대로 | 실행 중 변경은 사라짐 |
| 생성된 설정 (`/etc/snapraid.conf`, mount 유닛, samba 설정) | RAM | 매 부팅 재생성 | 원본은 `freeraid.yaml` |
| 시스템 설정 원본 | USB `config/` | 유지 | 변경할 때만 씀 |
| SSH 호스트 키, TLS 인증서 | USB `config/` | 유지 | 없으면 첫 부팅에 생성해 저장 (`freeraid-persist.service`) |
| machine-id | RAM | **매 부팅 새로 생성** | 저장하지 않기로 결정. 대신 DHCP 를 MAC 기준(`ClientIdentifier=mac`)으로 요청해 IP 가 바뀌지 않게 함 |
| `/var/log`, `/tmp` | RAM | 사라짐 | 중요 로그는 아래로 복사 |
| 작업 기록, 영구 로그, 설정 자동 백업 | 어레이 디스크 `/mnt/user/system/` | 유지 | 어레이가 시작된 뒤부터 |
| Docker 이미지·컨테이너 (`/var/lib/docker`) | 캐시 풀, 없으면 어레이 | 유지 | Docker 는 어레이 이후 시작 |
| 앱 설정 (appdata), VM 디스크 | 캐시 풀, 없으면 어레이 | 유지 | |

### USB 쓰기 원칙
- 설정 변경 시에만 쓴다. 상태 값·로그·통계는 절대 USB에 쓰지 않는다.
- FAT32 는 파일 이름 바꾸기의 원자성을 보장하지 않으므로, **새 파일 쓰기 → fsync → 기존 파일을 `.bak` 으로 → 새 파일을 원래 이름으로** 순서로 저장한다. 부팅 시 원본이 깨졌으면 `.bak` 을 쓴다.
- 어레이가 시작돼 있으면 `config/` 전체를 `/mnt/user/system/config-backup/` 에 날짜별로 자동 백업한다 (최근 30개).

### 이미지를 다시 쓸 때 설정 유지 (`internal/usbcopy`)
- 이미지 쓰기(balenaEtcher 등)는 USB 앞부분 약 1GB 만 덮어쓴다. `freeraidd` 가 `config/` 전체의 사본을 **USB 끝에서 64MB 앞**(파티션 밖)에 둔다. 1분마다 비교해 바뀌었을 때만, 그리고 종료할 때 쓴다. 칸 2개(4MB)를 번갈아 써서 쓰는 중 전원이 꺼져도 하나는 남는다.
- 부팅 때 `freeraid.yaml` 이 없으면 네트워크 설정을 읽기 전에 사본에서 되돌린다 (`freeraid-net.service`).
- 관리자 계정이 없으면 사본을 만들지 않는다. 모니터 메뉴의 "모든 설정 지우기" 는 사본도 지운다.
- 파티션 뒤에 자리가 없는 작은 USB 에서는 동작하지 않는다.

### 보안 주의
FAT32 에는 파일 권한이 없어서 **USB를 손에 넣은 사람은 config/ 전부를 읽을 수 있다.** 그래서:
- 비밀번호는 해시로만 저장한다.
- 평문 비밀(외부 서비스 토큰 등)은 USB에 두지 않는다. 필요해지면 별도 설계(암호화 저장)를 한다.
- SSH 호스트 키는 USB에 두는 것을 허용한다 (물리 접근이 전제되는 위험으로 판단). 이 판단은 문서에 남겨 사용자에게 알린다.

---

## 5. 이미지 빌드

| 항목 | 선택 |
|---|---|
| 도구 | mkosi |
| 베이스 | Debian 13 (Trixie), 패키지 버전은 snapshot.debian.org 날짜로 고정 |
| 출력 | `vmlinuz`, `initrd.img`, `rootfs.squashfs` (zstd 압축), `SHA256SUMS`, `VERSION` |
| 재현성 | `SOURCE_DATE_EPOCH` 고정(기본: 마지막 커밋 시각, 작업 트리가 깨끗할 때), 패키지 스냅샷 고정(`make image SNAPSHOT=20261130T000000Z`, snapshot.debian.org) → 슬롯 serial 도 이 시각. **확인 (2026-12, 같은 PC 에서 두 번):** vmlinuz·initrd·rootfs.squashfs 가 바이트 단위로 같음. 처음엔 squashfs 만 달랐고 원인은 4개 파일 — SvelteKit 버전(빌드 시각 → `SOURCE_DATE_EPOCH`), ldconfig 캐시·설치 로그(삭제). 다른 PC·CI 에서의 비교는 CI 를 만들 때 |
| 크기 목표 | squashfs 1GB 이하. **측정 (2026-12, VM):** squashfs 253 MiB, initrd 40 MiB, 커널 12 MiB — USB 이미지 1 GiB (A/B 두 슬롯 + 여유) |

포함할 패키지 (초안):

| 분류 | 패키지 |
|---|---|
| 기본 | linux-image, systemd, systemd-boot, live-boot, openssh-server, chrony |
| 디스크 | xfsprogs, e2fsprogs, btrfs-progs, gdisk, smartmontools, hdparm |
| 어레이 | snapraid, mergerfs |
| 공유 | samba, nfs-kernel-server, avahi-daemon |
| 앱/VM | docker.io (또는 docker-ce), qemu-system-x86, libvirt-daemon (Phase 3) |
| freeRaid | freeraidd, freeraid CLI, 웹 UI 빌드 결과, systemd 유닛 |

커널 모듈은 실행 중에 설치할 수 없으므로, NonRAID 모듈·GPU 드라이버처럼 필요한 모듈은 **이미지 빌드 시 포함** 한다.

```
image/
  mkosi.conf             배포판, 패키지, 출력 형식
  mkosi.extra/           이미지에 그대로 복사할 파일 (systemd 유닛 등)
  mkosi.postinst         freeraidd/웹 UI 설치, 서비스 활성화
  usb/                   USB 레이아웃 템플릿 (loader 설정 등)
scripts/
  create-usb.sh          USB 포맷 + 파일 복사
  run-vm.sh              QEMU 로 USB 이미지 부팅 (가상 디스크 포함)
```

---

## 6. 업데이트와 롤백

```
1. 업데이트 파일 다운로드 (vmlinuz, initrd, squashfs, SHA256SUMS, 서명)
2. 서명 검증 (ed25519) → SHA256 검증
3. 현재 쓰지 않는 슬롯(예: B)에 기록
4. loader 항목 freeraid-b+3.conf 생성, 기본값을 B 로 → 재부팅
5. systemd-boot 가 B 로 부팅하면서 시도 횟수 3 → 2
6. 부팅 성공 조건을 만족하면 systemd-bless-boot 가 "+2" 를 지움 → B 확정
7. 3번 연속 실패하면 systemd-boot 가 자동으로 A 로 부팅
```

- **부팅 성공 조건:** freeraidd 가 정상 응답하고, 어레이 자동 시작이 켜져 있다면 어레이가 시작됨. 둘 중 하나라도 5분 안에 안 되면 실패로 본다.
- **업데이트 금지 조건:** 스토리지 Job(sync, fix, 교체)이 실행 중일 때.
- 이전 슬롯은 다음 업데이트 전까지 남겨 두므로, UI에서 **"이전 버전으로 되돌리기"** 를 수동으로도 할 수 있다.
- 서명 키 (§10 Q4, 2026-12-05 결정): **개발용 키 + 배포용 키** 두 개를 모든 이미지가 믿는다. 공개키는 저장소의 `image/update-keys/{dev,release}.pub`. **개발용 비밀키는 개발자 PC**(`~/.config/freeraid/dev-signing`, `make release-dev`), **배포용 비밀키는 GitHub 에만** (Actions secret `RELEASE_SIGNING_KEY`). 버전 태그(`v…`)를 올리면 `.github/workflows/release.yml` 이 이미지를 만들고 검사한 뒤 서명해 GitHub 릴리스로 낸다. NAS 의 업데이트 주소는 `https://github.com/<owner>/<repo>/releases/latest/download/index.json` (저장소가 공개여야 NAS 가 로그인 없이 받는다). 키 하나를 잃어도 다른 키로 업데이트할 수 있고, 키를 바꿀 때는 새 공개키를 넣은 이미지를 기존 키로 서명해 내보낸다.

> **구현 (2026-12):**
> - 업데이트 = 서명된 목록 `index.json` + `index.json.sig`(ed25519). 목록에 슬롯 파일별 SHA-256·크기가 있어 파일 자체는 따로 서명하지 않는다. 출처는 `system.update_url` (https 또는 로컬 디스크의 `file://`)
> - 이미지가 믿는 공개키: `/usr/share/freeraid/update-keys/*.pub`. 개발·배포 이미지 모두 `image/update-keys/*.pub` (개발용 + 배포용 키)를 믿는다. `scripts/release-img.sh` 는 이미지 안의 키가 정확히 이 두 개인지 확인한다
> - 공간 (2026-12-16): 부팅 파티션에는 이미지 두 개만 들어간다고 본다. 받기 전에 여유 공간을 보고, 모자라면 예비 슬롯의 이전 이미지(이미 부팅 항목을 뺀 것)를 먼저 지운 뒤 받는다. 그래도 모자라면 아무것도 바꾸지 않고 거부한다. 업데이트 카드는 부팅 USB 여유 공간과, 다음 업데이트가 안 들어갈 수 있을 때 경고를 보여 준다. 새로 만드는 USB 이미지의 부팅 파티션은 최소 2 GiB (FAT32 는 나중에 늘릴 수 없고, 이미지는 첫해에 265 → 430 MB 로 커졌다)
> - 새 것 판단: 빌드마다 늘어나는 `serial`(빌드 시각). 이미지 안 `/usr/lib/freeraid/release.json` 과 슬롯의 `SERIAL`
> - 부팅 항목에 `sort-key freeraid` + `version <serial>` 를 쓰고 loader.conf 에서 `default` 를 뺐다 → systemd-boot 가 **가장 높은 버전을 먼저**, 시도 횟수가 바닥난(+0) 항목은 맨 뒤로. 새 슬롯은 `freeraid-b+3.conf`
> - 받기: 새 슬롯의 부팅 항목을 먼저 지움 → `images/b.new` 에 받으며 크기·SHA-256 확인 → 디렉터리 교체 → 그때 `+3` 항목 작성. 중간에 끊겨도 부팅 가능한 상태가 남는다. 각 단계 뒤 USB 파일시스템 flush
> - 확정: freeraidd 가 어레이 시작(자동 시작이 꺼져 있으면 데몬 시작) 1분 뒤 실행 중 슬롯 항목의 시도 횟수 표시를 지운다 (`systemd-bless-boot` 대신 직접 — 패키지 추가 없이)
> - **커널 옵션 `panic=30`:** 새 이미지가 깨져 initramfs 에서 멈추면 셸에서 기다리는 대신 30초 뒤 재부팅 → 시도 횟수가 줄어 결국 이전 슬롯으로 돌아간다
> - 수동 되돌리기: 실행 중 항목을 `+0-1`(실패)로, 다른 슬롯 항목을 확정 상태로 → 재부팅. 받아 둔 업데이트 취소 = 그 항목 삭제
> - 릴리스 만들기: `make release-dev` (`scripts/make-release.sh` + `cmd/frsign`)
> - 아직: 커널 외 패치를 재부팅 없이 적용(§6.2), kexec 빠른 재부팅, 매일 자동 확인

### 6.1 보안 업데이트

OS 가 RAM 에서 읽기 전용 이미지로 돌기 때문에 `apt upgrade` 로 고친 내용은 재부팅하면 사라진다. 그래서 **기준은 항상 새 이미지** 다: 보안 패치도 일반 업데이트와 똑같이 새 이미지로 배포하고 §6 의 A/B 흐름으로 적용한다. 이미지가 항상 검증된 한 덩어리여야 롤백이 의미 있다.

다만 매번 재부팅을 강요하지 않도록, 커널이 아닌 패치는 **재부팅 없이 지금 적용** 할 수 있다 (§6.2, Q7 결정).

```
Debian 보안 공지(DSA) 발표
 └▶ CI 예약 빌드 (매일): 최신 debian-security 스냅샷으로 이미지 재빌드
     └▶ 이전 릴리스와 패키지 목록 비교 → 보안 패치가 들어간 패키지가 있으면
         └▶ 패치 릴리스 발행 (예: 0.4.1 → 0.4.2), 릴리스 노트에 CVE·DSA 번호
             └▶ 각 NAS 의 freeraidd 가 하루 한 번 업데이트 목록 확인
                 └▶ 다운로드·서명 검증 → 비어 있는 슬롯에 미리 기록 (스테이징)
                     └▶ 알림: "보안 업데이트 준비됨 — 재부팅하면 적용"
```

| 항목 | 결정 (제안) |
|---|---|
| 배포 단위 | 전체 이미지. 버전 번호의 마지막 자리(패치)만 올린 **보안 릴리스** 는 기능 변경 없이 패키지 갱신만 담는다 |
| 빌드 주기 | CI 가 매일 재빌드해 변경된 보안 패키지가 있을 때만 발행. 원격 공격이 가능한 심각 취약점은 Debian 공지 후 **72시간 안** 발행을 목표 |
| 업데이트 확인 | freeraidd 가 하루 한 번 서명된 업데이트 목록(JSON)을 확인. 끌 수 있음 (오프라인 사용자) |
| 다운로드·기록 | 자동 (기본 켜짐). 비어 있는 슬롯에 미리 써 두므로 재부팅만 하면 적용 |
| 재부팅 | **기본은 사용자가 직접** — NAS 재부팅은 스트리밍·백업을 끊기 때문. 원하면 "유지보수 시간대 자동 재부팅"(예: 매주 일요일 04:00, 스토리지 Job 이 없을 때만)을 켤 수 있음 |
| 알림 | 헤더 배지 Warning + 알림 카드. 심각도(Critical/High)와 CVE 목록, 적용 후 바뀌는 패키지 표시 |
| 투명성 | 릴리스마다 **패키지 목록(SBOM)** 공개, `freeraid version --packages` 로 설치된 버전 확인 |
| 컨테이너 | Docker 앱은 OS 와 별개로 앱 업데이트 기능(Phase 3)으로 갱신. OS 보안 업데이트가 앱을 건드리지 않음 |
| 문제가 생기면 | A/B 롤백 그대로 — 3회 부팅 실패 시 자동 복귀, UI 에서 수동 복귀 |

### 6.2 재부팅 없이 적용 (커널 외 패치)

보안 패치 대부분은 openssl·openssh·samba 같은 일반 프로그램이고, 이들은 패키지를 바꾸고 해당 서비스만 재시작하면 된다. 커널은 재부팅 없이 고칠 현실적인 방법이 없다 (Debian 에 무료 공식 livepatch 없음).

```
보안 릴리스가 스테이징됨 (다음 부팅용 슬롯에 새 이미지가 이미 기록됨)
 └▶ 릴리스 목록의 "바뀐 패키지" 확인
     ├▶ 커널(linux-image-*) 포함 → "재부팅 필요" 표시, 지금 적용 불가
     └▶ 커널 미포함 → [지금 적용] 버튼 (또는 자동 적용 설정)
         └▶ 새 이미지에 든 것과 **같은 .deb** 를 RAM 위 overlay 에 설치 (서명 검증된 릴리스 안의 파일만)
             └▶ 영향받는 서비스만 재시작 (needrestart 방식: 바뀐 라이브러리를 쓰는 프로세스)
                 └▶ 상태: "적용됨 (실행 중) — 다음 재부팅 때 같은 내용의 정식 이미지로 전환"
```

| 항목 | 결정 |
|---|---|
| 기준 | 항상 이미지. RAM 핫픽스는 **스테이징된 이미지와 같은 패키지** 만 — 다음 부팅에서 정식 이미지로 넘어가므로 어긋난 상태가 남지 않음 |
| 대상 | 커널 외 패키지. glibc·systemd 처럼 거의 모든 프로세스가 쓰는 것은 "재부팅 권장" 으로 표시 (서비스 재시작이 사실상 재부팅과 같음) |
| 자동 적용 | 기본 켜짐: 커널 외 보안 패치는 유지보수 시간대에 자동 적용 (스토리지 Job 이 없을 때). 끌 수 있음 |
| 실패 시 | 설치·서비스 재시작이 실패하면 "재부팅해서 적용" 으로 안내. 재부팅하면 정식 이미지라 깨끗한 상태로 돌아옴 |
| 재부팅 시간 단축 | 재부팅이 필요할 때는 kexec 로 펌웨어 POST 를 건너뛰는 "빠른 재부팅" 을 기본으로 (서버 보드는 POST 만 1~3분). 실제 하드웨어에서 측정 필요 |
| 메모리 | 핫픽스 패키지는 RAM overlay 를 차지 (보통 수십 MB). 최소 RAM 4GB 기준에서 문제 없음 |

재부팅해도 데이터 위험은 없다 — SnapRAID 는 실시간 패리티가 아니라 비정상 종료 후 전체 검사가 필요 없다. 재부팅의 비용은 서비스 중단 시간(공유·스트리밍·Docker)이다.

#### 베이스 OS 수명
Debian 13 은 일반 보안 지원 약 3년 + LTS 약 2년이다. 보안 지원이 끝나기 **최소 6개월 전** 에 다음 Debian 기반 이미지(메이저 버전)로 넘어간다. 메이저 업그레이드도 같은 A/B 흐름이라 실패하면 되돌릴 수 있다.

#### 패치 전까지 피해를 줄이는 기본 설정
업데이트 사이의 공백을 줄이는 것만큼, **공격받을 표면 자체를 작게** 유지한다.

- 이미지에 필요한 패키지만 넣는다 (컴파일러·개발 도구 없음).
- SSH 는 기본 꺼짐. 켜면 키 인증만 허용.
- 방화벽(nftables) 기본 정책: 들어오는 연결 거부, 웹 UI·SMB·NFS 는 **같은 내부망(LAN)에서만** 허용.
- 웹 UI 는 로그인 필수 (Phase 2), 외부(인터넷) 노출은 기본으로 하지 않고 UI 에서 경고.
- 서비스는 가능한 한 root 가 아닌 사용자와 systemd 샌드박스 옵션으로 실행.

---

## 7. USB 만들기

1. `scripts/create-usb.sh /dev/sdX` — 대상이 이동식 장치인지 확인 → 확인 입력 → FAT32 포맷(라벨 `FREERAID`) → 부트로더·이미지(A 슬롯)·빈 `config/` 복사
2. 나중에 GUI 설치 도구(Windows/macOS/Linux)로 대체한다.
3. 첫 부팅: 웹 UI 접속 → 관리자 비밀번호 설정 → 네트워크 확인 → 디스크 할당(또는 가져오기)

### USB 고장 대비
- 웹 UI에서 **설정 백업 다운로드** (`config/` 압축 파일)
- 새 USB를 만들고 백업 파일을 `config/` 에 풀면 그대로 복구된다.
- 디스크 할당이 by-id 로 저장돼 있으므로, 새 USB로 부팅해도 어레이를 그대로 인식한다.

---

## 8. 최소 사양

| 항목 | 최소 | 권장 |
|---|---|---|
| CPU | x86-64, UEFI 부팅 | 가상화 지원(VT-x/AMD-V) — VM 쓸 경우 |
| RAM | 4GB | 8GB 이상 (Docker·VM 사용 시 더) |
| 부팅 USB | 4GB, USB 2.0 이상 | 8~32GB, 신뢰할 수 있는 제조사 |

RAM 중 OS가 차지하는 양은 squashfs 크기 + 실행 중 overlay 쓰기분이다. 이미지를 실제로 빌드한 뒤 측정해 이 표를 갱신한다.

---

## 9. 테스트

QEMU + OVMF(UEFI 펌웨어)로 **USB 이미지 파일을 USB 장치로** 붙여 부팅한다. 이 환경이 그대로 SnapRAID 백엔드의 통합 테스트 환경이 된다.

```
qemu-system-x86_64 -enable-kvm -m 4G \
  -bios OVMF.fd \
  -drive if=none,id=usb,format=raw,file=freeraid-usb.img -device usb-ehci -device usb-storage,drive=usb \
  -drive file=parity.qcow2,if=virtio -drive file=disk1.qcow2,if=virtio ...
```

| 시나리오 | 확인 |
|---|---|
| 기본 부팅 | 웹 UI 접속, `/` 가 overlay(tmpfs)인지, USB 를 빼도 동작하는지 |
| 설정 유지 | 설정 변경 → 재부팅 → 유지됨, ssh 호스트 키 동일 |
| 부팅 순서 | Docker 가 어레이 이후에 시작, 어레이가 없으면 Docker 미시작 + 알림 |
| 업데이트 | B 슬롯 업데이트 → 정상 부팅 → 확정 |
| 롤백 | 일부러 깨진 B 이미지 → 3회 실패 후 A 로 자동 복귀 |
| 설정 파일 손상 | `freeraid.yaml` 을 깨뜨림 → `.bak` 으로 부팅, 알림 |

`make image`, `make usb-img`, `make test-vm` 으로 묶는다.

> **개발 환경 메모:** 개발 PC(AMD, WSL2)는 Windows 가 WSL 에 CPU 가상화(SVM)를 넘겨주지 않아 WSL 안에서 KVM 을 쓸 수 없다. 그래서 통합 테스트 VM 은 **Hyper-V 2세대 VM** 으로 돌린다 (`scripts/hyperv/`). 부팅 디스크는 USB 대신 같은 이미지를 변환한 VHDX 다. live-boot 는 버스가 아니라 라벨로 매체를 찾으므로 동작은 같다.

### 9.1 VM 테스트의 한계

VM 에서 통과한 것은 **"VM 에서 확인됨"** 이지 실제 하드웨어에서 동작한다는 뜻이 아니다. 테스트 보고에서는 둘을 반드시 구분한다.

| 영역 | VM 에서 보이는 것 | 실제와의 차이 |
|---|---|---|
| SMART / 온도 | Hyper-V 가상 디스크도 `smart_status: passed` 를 돌려줌 | **값에 의미가 없다.** 실제 HDD/NVMe 의 SMART 속성, 온도, 경고 파싱은 실물로만 검증 가능 |
| 스핀다운 | 가상 디스크는 잠들지 않음 | `smartctl -n standby` 가 디스크를 깨우지 않는지, 상태 조회 주기가 스핀다운을 방해하지 않는지 실물 HDD 필요 |
| 디스크 식별 | `scsi-3600224…` | 실물은 `ata-모델_시리얼`, `nvme-…`, USB 브리지는 시리얼이 없거나 중복될 수 있음 |
| 부팅 매체 | SCSI 가상 디스크 | USB 인식 지연(live-boot 대기), USB 2.0 속도로 `toram` 복사 시간, 저가 USB 의 읽기 오류 |
| 펌웨어 / 부트로더 | Hyper-V UEFI, Secure Boot 끔 | 메인보드마다 다른 UEFI 동작, 기본으로 켜진 Secure Boot, 부팅 순서, CSM(레거시) 모드 |
| 드라이버 | Hyper-V 가상 장치(hv_*) | 실제 NIC(Realtek, Intel i225/i226), SATA/HBA(AHCI, mpt3sas), NVMe. 유선 랜카드 펌웨어는 넣었지만 실물로 확인하지 않음 |
| 전원 / 장애 | 깔끔한 종료·재시작만 | 정전, 디스크 기동 전류, 디스크 핫플러그·탈락, 실행 중 USB 제거 |
| 성능 | 호스트 SSD 위 가상 디스크 | 패리티 sync/scrub 속도, 여러 HDD 동시 처리량, RAM 사용량 |
| 네트워크 | Default Switch(NAT) | 실제 LAN 에서 SMB 공유 검색, mDNS 이름, DHCP 환경 차이 |

### 9.2 실제 하드웨어 확인 목록 (공개 전 필수)

준비물: 안 쓰는 데스크톱 또는 미니 PC, **크기가 서로 다른** 중고 HDD 3~4개, USB 메모리 2개.

- [ ] USB 부팅: 일반 USB 2.0/3.0 메모리, Secure Boot 켜진 상태에서의 안내, 꺼진 상태에서 부팅
- [ ] `toram` 복사 시간과 부팅 후 USB 제거 시 동작
- [ ] 온보드 NIC 동작 (펌웨어 필요 여부 확인)
- [ ] 디스크 by-id, 시리얼, 시스템(부팅) 디스크 판별
- [ ] SMART: 정상 디스크, 재할당 섹터가 있는 디스크, NVMe
- [ ] 스핀다운 후 대시보드 폴링이 디스크를 깨우지 않음
- [ ] SnapRAID sync/scrub 속도, 디스크 하나 분리 후 fix 로 복구
- [ ] 정전(전원 차단) 후 재부팅: 설정 파일·어레이 무결성
- [ ] 실제 LAN 에서 웹 UI·SMB 접근

1차로 위 항목이 되면, 나중에 만든 기능을 확인한다 (모두 VM 에서만 확인됨):

- [ ] 전원: 종료·다시 시작, Wake-on-LAN 으로 켜기, 예약 전원이 아침에 켜는지 (BIOS 의 RTC 알람)
- [ ] UPS: USB 로 인식, 플러그를 뽑아 정전 흉내 → 설정한 시간 뒤 안전하게 종료
- [ ] 랜 포트 묶기: 공유기에 두 선을 꽂고 하나씩 뽑기, 주소가 그대로인지
- [ ] 고정 IP 변경과 90초 되돌리기, 모니터 콘솔 메뉴를 실제 키보드로
- [ ] 도메인: 실제 DuckDNS 또는 Cloudflare 계정으로 인증서 받기, 공유기의 DNS 리바인딩 보호
- [ ] SSD 캐시, Docker 앱
- [ ] VM: Windows 설치, 그래픽카드·USB 장치 연결, 성능
- [ ] 시놀로지 디스크 가져오기 (복사본이나 중요하지 않은 디스크로)
- [ ] 업데이트와 이전 버전으로 되돌리기

### 9.3 실제 하드웨어 대비 이미지 보강 (검토 대기)

- **결정 (2026-12-03):** CPU 마이크로코드(Intel·AMD, initrd 에서 적용)와 유선 랜카드 펌웨어(Realtek·Broadcom)를 넣는다. 그래픽카드·와이파이·블루투스는 넣지 않는다 (영상 변환 가속이 필요해지면 그래픽카드 추가)
- 가상 디스크처럼 SMART 값이 의미 없는 장치를 구분할 방법 (모델명 `Virtual Disk` 등) — 최소한 UI 에 "가상 장치" 표시

---

## 10. 결정 사항

| # | 질문 | 결정 |
|---|---|---|
| Q1 | 구형 BIOS(레거시) 부팅 지원 | 1차 버전은 UEFI 전용. 수요가 확인되면 GRUB 으로 추가 |
| Q2 | initrd | Debian live-boot 로 시작 |
| Q3 | 매 부팅마다 squashfs SHA256 검증 | 하지 않음 (업데이트 시에만 검증, 부팅 시간 절약). USB 불량 의심 시 UI에서 수동 검사 |
| Q4 | 업데이트 서명 키 관리 | **결정 (2026-12-05)**: 개발용 키 + 배포용 키를 모두 믿음. 배포용 비밀키는 GitHub secret 에만 둔다 |
| Q5 | 시스템 데이터 경로 | `/mnt/user/system/` (작업 기록, 로그, 설정 백업) |
| Q6 | 최소 RAM | 4GB 권장 유지, **2GB 에서도 NAS 기능만은 동작할 것으로 봄** (측정: 부팅 직후 사용 685 MB = RAM 에 복사한 이미지 359 MB + 실행 약 330 MB, VM 4 GB). Docker·VM 을 쓰면 그만큼 더. 실제 하드웨어에서 확인 후 확정 |
| Q7 | 보안 업데이트 적용 방식 (§6.1, §6.2) | **결정:** 기준은 항상 새 이미지 (자동 다운로드·스테이징). 커널 외 패치는 같은 패키지를 RAM 에 설치하고 서비스만 재시작해 재부팅 없이 적용, 커널 패치는 재부팅 필요 (기본은 사용자가 직접, 유지보수 시간대 자동 재부팅은 선택, kexec 빠른 재부팅) |
| Q8 | 심각 취약점 패치 목표 시간 (§6.1) | **검토 대기** — 제안: Debian 공지 후 72시간 |

---

## 10.1 측정값 (VM, 2026-12)

| 항목 | 값 | 비고 |
|---|---|---|
| squashfs / initrd / 커널 | 293 / 56 / 12 MiB | Docker·QEMU·UPS·펌웨어 포함. 커널과 initrd 를 squashfs 에서 빼 70 MB 줄임 |
| 부팅 후 RAM 사용 | 685 MB | 이 중 307 MB 는 toram 으로 RAM 에 복사한 이미지 |
| 실행 중 프로세스 (RSS) | smbd 26 MB, freeraidd 19 MB, systemd 계열 각 8–15 MB | SMB 공유 있음, Docker·VM 없음 |
| 부팅 시간 | 커널 2.2 s + 사용자 공간 3.6 s = 5.8 s | 펌웨어(POST)·USB 읽기 제외. USB 2.0 이면 이미지 복사에 약 10 s 더 |

실제 하드웨어에서 다시 재서 최소 사양을 확정한다 (§9.2).

## 11. 구현 순서

1. **이미지 빌드:** mkosi 로 kernel + initrd + squashfs 생성, QEMU 에서 `toram` 부팅 확인
2. **USB 레이아웃:** systemd-boot + A 슬롯, `create-usb.sh`, `run-vm.sh`
3. **영구 설정:** `/boot` 마운트, ssh 키 복원, 설정 fallback(파일 → `.bak` → 내장) — 구현됨, VM 에서 재부팅·손상 시나리오 확인. 안전한 설정 *저장*(§4 쓰기 순서)은 설정 변경 UI 가 생길 때 구현
4. **부팅 순서:** 어레이 → Docker → VM 의존 관계 (systemd 유닛)
5. **A/B 업데이트:** 슬롯 기록, 부팅 시도 횟수, bless, 수동 롤백 UI
6. **보안 업데이트 파이프라인:** CI 매일 재빌드·패키지 비교·패치 릴리스, freeraidd 업데이트 확인·스테이징·알림, 커널 외 패치 재부팅 없이 적용(§6.2), kexec 빠른 재부팅, 방화벽 기본 정책

1~2단계가 끝나면 SnapRAID 백엔드 통합 테스트를 이 VM 위에서 진행한다.
