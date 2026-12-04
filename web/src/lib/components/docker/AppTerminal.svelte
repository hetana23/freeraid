<script lang="ts">
	// A shell inside an app's container (xterm.js, loaded only when opened).
	import '@xterm/xterm/css/xterm.css';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';

	let { name, onclose }: { name: string; onclose: () => void } = $props();
	let box: HTMLDivElement;
	let status = $state('연결하는 중…');

	$effect(() => {
		let stop = () => {};
		let gone = false;
		Promise.all([import('@xterm/xterm'), import('@xterm/addon-fit')]).then(([{ Terminal }, { FitAddon }]) => {
			if (gone) return;
			const term = new Terminal({ fontSize: 13, cursorBlink: true, theme: { background: '#000000' } });
			const fit = new FitAddon();
			term.loadAddon(fit);
			term.open(box);
			const ws = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/v1/apps/${encodeURIComponent(name)}/terminal`);
			ws.binaryType = 'arraybuffer';
			const keys = new TextEncoder();
			const size = () => {
				fit.fit();
				if (ws.readyState === WebSocket.OPEN) ws.send(`${term.cols},${term.rows}`);
			};
			const seen = new ResizeObserver(size);
			seen.observe(box);
			ws.onopen = () => {
				status = '';
				size();
				term.focus();
			};
			ws.onmessage = (e) => term.write(new Uint8Array(e.data));
			ws.onclose = () => (status = status ? '터미널을 열지 못했습니다. 앱이 켜져 있는지 확인하세요' : '연결이 끝났습니다');
			term.onData((d) => ws.readyState === WebSocket.OPEN && ws.send(keys.encode(d)));
			stop = () => {
				seen.disconnect();
				ws.onclose = null;
				ws.close();
				term.dispose();
			};
		}, () => (status = '터미널을 불러오지 못했습니다'));
		return () => {
			gone = true;
			stop();
		};
	});
</script>

<Dialog title={`${name} 터미널`} wide {onclose}>
	<div class="screen" bind:this={box}></div>
	{#snippet actions()}
		<span class="muted" role="status">{status}</span>
		<Button onclick={onclose}>닫기</Button>
	{/snippet}
</Dialog>

<style>
	.screen {
		height: 60vh;
		overflow: hidden;
		padding: var(--sp-2);
		border-radius: var(--r-control);
		background: #000;
	}

	span {
		flex: 1;
		align-self: center;
	}
</style>
