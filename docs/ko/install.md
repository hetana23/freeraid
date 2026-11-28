# 설치 (실제 PC)

> 아직 개발 중입니다. 지금까지의 시험은 Hyper-V VM 에서만 했습니다 — 실제 하드웨어에서는 처음 시험하는 단계입니다. 중요한 데이터가 있는 디스크로 시작하지 마세요.

## 필요한 것

- UEFI 부팅이 되는 x86-64 PC, RAM 4GB 이상
- USB 스틱 2GB 이상 (부팅·설정용. OS 는 부팅 때 RAM 으로 올라가므로 USB 는 거의 쓰지 않음)
- 데이터용 HDD/SSD (1개부터)
- 같은 네트워크의 다른 PC (웹 UI 로 설정)

## 1. USB 만들기

이미지 빌드: `make image usb-img` → `dist/freeraid-usb.img`

- **Linux:** `sudo scripts/create-usb.sh` — USB 디스크 목록에서 고르면 미리보기를 보여주고 확인 후 씁니다. 시스템 디스크·마운트된 디스크·USB 가 아닌 디스크는 거부합니다. 이미 freeRaid USB 면 기존 설정(`config/`)을 먼저 백업합니다.
- **Windows / macOS:** [balenaEtcher](https://etcher.balena.io/) 로 `freeraid-usb.img` 를 USB 에 씁니다 (Rufus 는 "DD 이미지" 모드).

## 2. 부팅

1. BIOS/UEFI 설정에서 USB 를 첫 부팅 장치로 (Secure Boot 는 아직 지원하지 않음 — 끄기)
2. 모니터를 연결했다면 접속 주소가 보입니다: `Web UI: http://192.168.x.x/`
3. 모니터가 없으면 공유기 관리 화면에서 `freeraid` 라는 기기의 주소를 찾습니다

## 3. 웹 UI 첫 설정

1. 다른 PC 의 브라우저로 `http://<주소>/` 접속
2. **관리자 비밀번호 만들기** (8자 이상). 처음 접속한 사람이 정하므로 설치 직후 바로 하세요. 같은 내부망에서만 가능합니다
3. **디스크** 화면에서 어레이 만들기 (또는 기존 디스크 가져오기)
4. **공유** 화면에서 사용자와 공유 폴더 만들기 → Windows 탐색기 `\\<주소>\<공유>`

## 계정 정리

| 계정 | 기본값 |
|---|---|
| 웹 UI 관리자 | 없음 — 첫 접속에서 만듦. 잊으면 USB 의 `config/admin.hash` 삭제 후 재부팅 |
| 리눅스 root | **로그인 불가** (잠김). 콘솔에는 접속 주소만 표시 |
| SSH | 꺼짐. 켜면 공개키로만 `root` 접속 (시스템 화면) |
| 공유(SMB) 사용자 | 없음 — 공유 화면에서 만듦 |

개발용 이미지(`make image-dev`)에는 콘솔 로그인 `root / freeraid` 가 들어 있고 콘솔에 "DEVELOPMENT IMAGE" 라고 표시됩니다. 실제 설치에 쓰지 마세요.
