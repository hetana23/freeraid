# 가상머신 (성능 중심)

- 상태: **구상** (2026-11-28) — 구현 전. 성능 수치는 목표이며 실제 하드웨어에서 측정해 확정
- 관련: [design-cache-pool.md](design-cache-pool.md) (VM 디스크 위치, SSD 수명, 백업), [design-docker.md](design-docker.md) (캐시 풀, 패리티 제외), [design-os-image.md](design-os-image.md) (부팅 항목·커널 옵션은 USB 의 loader 설정)

## 1. 목표

**VM 이 호스트 성능을 거의 그대로 쓰게 한다.** 게임용 Windows VM(GPU 패스스루), 작업용 Linux VM, 홈 서버 VM 이 대상이다.

| 항목 | 목표 (베어메탈 대비, 실측으로 확정) |
|---|---|
| CPU (고정 코어) | 95% 이상 |
| 디스크 (NVMe 통째 패스스루) | 95% 이상 |
| 디스크 (SSD 위 raw 이미지, virtio) | 80% 이상 |
| GPU 패스스루 | 95% 이상 |
| 네트워크 (virtio + vhost) | 회선 속도 |

호스트(NAS)에는 최소한만 남긴다: 기본 **1코어(+하이퍼스레드 짝) + 2GB RAM**. 사용자가 그보다 더 주려고 하면 경고하되 막지는 않는다.

## 2. 핵심 결정

| 항목 | 결정 | 이유 |
|---|---|---|
| 하이퍼바이저 | **KVM + QEMU** | 리눅스 표준, 패스스루·성능 기능이 가장 성숙 |
| 관리 계층 | **libvirt** (Debian 13 의 모듈형 데몬 `virtqemud` 등, QEMU 드라이버만) | CPU 고정·hugepages·NUMA·VFIO·TPM·OVMF 가 모두 XML 설정으로 검증돼 있다. QEMU 를 직접 띄우는 것보다 가볍지는 않지만 직접 구현할 부분이 훨씬 적다. 데몬은 소켓 활성화 — VM 이 없으면 돌지 않음 |
| VM 정의 저장 | `/boot/config/vms/<이름>.xml` (libvirt XML) — 부팅 때 `virsh define` | RAM OS. 설정 백업에 VM 정의가 포함 |
| VM 디스크 위치 | ① **디스크·NVMe 통째 패스스루** (최고 성능) ② **캐시 풀(SSD)의 raw 이미지** (기본) ③ qcow2 (스냅샷이 필요할 때만, 느림). **mergerfs 풀 경로 금지** | FUSE 위의 VM 디스크는 매우 느리다. 계속 바뀌는 큰 파일은 SnapRAID 패리티를 망치므로 패리티 대상에서 제외 |
| 시작/정지 | 어레이 시작 → (Docker) → VM. 정지는 ACPI 종료 → 기다림(기본 90초) → 강제 종료. VM 별 자동 시작 | 기존 AfterStart/BeforeStop 훅 |

## 3. 성능 설정

### CPU
- **`host-passthrough`** CPU 모델, 토폴로지(소켓·코어·스레드)를 실제와 맞춤
- **vCPU 고정(pinning):** vCPU 를 실제 코어에 1:1 고정, 하이퍼스레드 짝을 같은 VM 에. 화면은 코어 지도(물리 코어·HT 짝·NUMA 노드)에서 클릭으로 고름
- **emulator·iothread 고정:** QEMU 자체 스레드와 디스크 I/O 스레드는 호스트용 코어로
- **코어 격리(고급):** 커널 옵션 `isolcpus`·`nohz_full`·`rcu_nocbs` 로 VM 코어에서 호스트 작업을 뺀다 — 재부팅 필요, 부팅 USB 의 loader 항목에 저장
- **NUMA:** 여러 소켓/칩렛 CPU 에서 메모리를 같은 노드로 (`numatune strict`)
- VM 실행 중 CPU 주파수 정책을 `performance` 로

### 메모리
- **hugepages:** 1 GiB(가능하면) 또는 2 MiB 페이지. 부팅 때 예약(커널 옵션, 확실) 또는 실행 중 할당(편하지만 조각화로 실패할 수 있음)
- 메모리 잠금(`locked`), **balloon 끔** (성능 VM)
- 호스트용 예약분을 뺀 범위에서만 할당하게 화면이 계산

### 디스크
- **virtio-blk** (또는 virtio-scsi) + **iothread**, `cache=none`, `io=io_uring`(지원 시) 또는 `native`, discard/TRIM 전달
- 통째 패스스루: `/dev/disk/by-id/...` 블록 장치 연결, 또는 NVMe 컨트롤러 자체를 VFIO 로 (가장 빠름)
- 어레이·캐시에 속한 디스크는 패스스루 목록에서 제외 (실수로 데이터 디스크를 VM 에 넘기는 사고 방지)

### 네트워크
- **virtio-net + vhost-net**, 멀티큐(vCPU 수만큼)
- 호스트 NIC 에 **브리지(br0)** 를 만들어 VM 이 공유기에서 직접 IP 를 받게 (기본). NAT 는 선택
- 고급: SR-IOV VF 또는 NIC 통째 VFIO 패스스루

### GPU·USB 패스스루
- **IOMMU 그룹 화면:** 장치별 그룹·드라이버·패스스루 가능 여부 표시. 그룹이 섞인 경우 경고 (ACS override 는 기본 제공하지 않음 — 보안상 위험)
- **VFIO 바인딩:** 고른 장치를 부팅 때 `vfio-pci` 에 묶음 (USB 의 설정 → initrd 단계). 호스트가 쓰는 GPU 는 하나 남기거나, 헤드리스면 전부 넘길 수 있음
- GPU ROM 파일 지정(일부 카드 필요), 오디오 함수 같이 넘기기
- Windows 게임용: Hyper-V enlightenments (relaxed, vapic, spinlocks, stimer, synic, frequencies), `hpet` 끔, `hypervclock`, 필요 시 `kvm hidden`
- USB: 장치 단위(vendor:product) 또는 **USB 컨트롤러 통째**(핫플러그·지연 면에서 좋음)

### 펌웨어·기타
- **OVMF(UEFI) + Secure Boot + swtpm(TPM 2.0)** — Windows 11 요구사항
- virtio-win 드라이버 ISO 를 Windows 템플릿에 자동 연결
- 콘솔: GPU 패스스루가 없으면 noVNC(웹 콘솔, freeraidd 가 WebSocket 중계). 있으면 그 GPU 출력

## 4. 커널·부팅 설정

- IOMMU: Intel `intel_iommu=on iommu=pt`, AMD 는 기본 켜짐 + `iommu=pt`
- hugepages, isolcpus, vfio-pci ids 는 **부팅 USB 의 loader 항목 커널 옵션** 으로 저장 (A/B 두 슬롯 모두). 화면에서 바꾸고 "재부팅 필요" 표시
- 잘못된 옵션으로 부팅이 안 될 때를 대비해 loader 메뉴에 "기본 옵션으로 부팅" 항목을 항상 둔다

## 5. 화면

- **VM 목록:** 상태, 할당 코어·메모리, 콘솔 열기, 시작/종료/강제 종료/재시작
- **VM 만들기:** 템플릿(Windows 11, Windows 10, Ubuntu, Debian, 기타) → 코어 지도에서 코어 고르기, 메모리, 디스크(패스스루/캐시 이미지 크기), GPU·USB, 네트워크(브리지/NAT) → 미리보기
- **고급:** XML 직접 편집 (libvirt 검증 통과해야 저장)
- **성능 점검:** IOMMU 켜짐, hugepages 예약, 코어 격리 상태, 호스트 예약분 — 빠진 항목 안내

## 6. 구현 순서

1. 캐시 풀 (Docker 와 같은 선행 작업)
2. 패키지: qemu-system-x86, libvirt(모듈형 데몬), ovmf, swtpm — 이미지 크기 측정
3. VM 정의 USB 저장/부팅 시 등록, 시작·정지 순서, 목록·상태 API (mock 대체)
4. 만들기 마법사 + noVNC 콘솔, 브리지 네트워크
5. CPU 고정·hugepages·iothread·NUMA
6. IOMMU 그룹 화면, VFIO 바인딩, GPU/USB/NVMe 패스스루
7. 코어 격리·커널 옵션 편집, 성능 점검 화면
8. 실제 하드웨어 벤치마크 (CPU·fio·GPU) 로 §1 목표 확정

## 7. 확인할 것 (구현 때)

- Debian 13 libvirt 모듈형 데몬 구성, 소켓 활성화로 VM 없을 때 상주하지 않는지
- RAM OS 에서 libvirt 상태(`/var/lib/libvirt`)·swtpm 상태(TPM 데이터는 VM 별로 영구 보관 필요 → 캐시 풀) 위치
- 이미지 크기 증가분 (QEMU + OVMF 는 수백 MB 가능 — "가볍고 빠르게" 목표와 균형: 별도 확장 패키지로 분리할지 검토)
