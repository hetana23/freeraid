// noVNC ships no types; this is the part the VM console uses.
declare module '@novnc/novnc/lib/rfb.js' {
	export default class RFB extends EventTarget {
		constructor(target: Element, url: string, options?: object);
		scaleViewport: boolean;
		focusOnClick: boolean;
		disconnect(): void;
		sendCtrlAltDel(): void;
		focus(): void;
	}
}
