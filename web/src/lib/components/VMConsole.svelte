<script lang="ts">
	// The VM's screen in the browser (noVNC, loaded only when opened).
	import Button from '#lib/ui/Button.svelte';

	let { name, onclose }: { name: string; onclose: () => void } = $props();
	let screen: HTMLDivElement;
	let dialog: HTMLDialogElement;
	let status = $state('연결하는 중…');
	type Client = { disconnect(): void; sendCtrlAltDel(): void; focus(): void };
	let rfb = $state.raw<Client | null>(null);

	$effect(() => {
		let gone = false;
		let c: Client | null = null;
		dialog.showModal();
		import('@novnc/novnc/lib/rfb.js').then(
			(mod) => {
				if (gone) return;
				// CommonJS: the class may be one level down.
				const m = mod.default as unknown as { default?: typeof mod.default };
				const RFB = m.default ?? mod.default;
				const r = new RFB(screen, `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/v1/vms/${encodeURIComponent(name)}/console`);
				r.scaleViewport = true;
				r.addEventListener('connect', () => ((status = ''), r.focus()));
				r.addEventListener('disconnect', () => (status = '연결이 끊겼습니다 — VM 이 꺼졌거나 다시 시작했습니다'));
				rfb = c = r;
			},
			() => (status = '콘솔을 불러오지 못했습니다')
		);
		return () => {
			gone = true;
			c?.disconnect();
		};
	});
</script>

<dialog bind:this={dialog} {onclose} oncancel={(e) => e.preventDefault()} aria-label={`${name} 화면`}>
	<header>
		<strong>{name}</strong>
		<span class="muted" role="status">{status}</span>
		<span class="grow"></span>
		<Button disabled={!rfb || !!status} onclick={() => rfb?.sendCtrlAltDel()}>Ctrl+Alt+Del</Button>
		<Button onclick={() => dialog.close()}>닫기</Button>
	</header>
	<div class="screen" bind:this={screen}></div>
</dialog>

<style>
	dialog {
		width: min(96vw, 80rem);
		height: 92vh;
		padding: 0;
		border: 1px solid var(--border);
		border-radius: var(--r-card);
		background: var(--surface);
		color: var(--text);
	}

	dialog[open] {
		display: flex;
		flex-direction: column;
	}

	header {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--sp-2);
		padding: var(--sp-2) var(--sp-3);
	}

	.grow {
		flex: 1;
	}

	.screen {
		flex: 1;
		min-height: 0;
		background: #000;
	}
</style>
