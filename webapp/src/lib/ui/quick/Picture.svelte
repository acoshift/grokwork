<script lang="ts">
	import { onMount } from 'svelte';
	import { Zoom, type Bar } from './zoom.svelte';
	// A picture that fits the stage and can be zoomed.
	let { src, name, stage, bar, onfail }: { src: string; name: string; stage: HTMLElement; bar: Bar; onfail: () => void } = $props();
	const zoom = new Zoom();
	let img: HTMLImageElement;
	let size = $state.raw<{ w: number; h: number }>();
	let room = $state.raw({ w: 1, h: 1 });
	// Small pictures keep their size. An SVG without one says 0 in some browsers.
	const fit = $derived(size ? Math.min(1, room.w / size.w, room.h / size.h) : 1);
	onMount(() => {
		const el = stage;
		const off = zoom.attach(el, () => img);
		const see = new ResizeObserver(() => (room = { w: el.clientWidth, h: el.clientHeight }));
		see.observe(el);
		return () => (off(), see.disconnect());
	});
	function loaded(ev: Event) {
		const img = ev.currentTarget as HTMLImageElement;
		if (!img.isConnected) return; // It arrived after the next file was opened.
		size = { w: img.naturalWidth || 800, h: img.naturalHeight || 800 };
		// At least to the picture's own pixels.
		zoom.max = Math.max(5, 2 / Math.min(1, room.w / size.w, room.h / size.h));
		bar.zoom = zoom;
	}
	function twice(ev: MouseEvent) {
		if (!navigator.maxTouchPoints) zoom.to(zoom.z > 1.05 ? 1 : 2.5, ev.clientX, ev.clientY);
	}
</script>

<div class="fit">
	<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
	<img bind:this={img} {src} alt={name} draggable="false" style:width={size ? `calc(${size.w * fit}px * var(--z, 1))` : undefined} class={{ off: !size }} onload={loaded} onerror={onfail} ondblclick={twice} />
</div>

<style>
	.fit {
		display: grid;
		place-items: center;
		width: max-content;
		min-width: 100%;
		min-height: 100%;
	}
	img {
		display: block;
		height: auto;
		/* A drawing with a clear background is often made for white paper. */
		background: #fff;
	}
	.off {
		visibility: hidden;
	}
</style>
