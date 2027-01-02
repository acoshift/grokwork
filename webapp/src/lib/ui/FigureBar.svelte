<script lang="ts">
	import type { Tone } from '#lib/format.ts';
	// A figure and how large it is beside the others, or how much of a limit is used.
	interface Props {
		label: string;
		value: string;
		/** 0 to 1. */
		part: number;
		/** Where a limit starts to matter, 0 to 1. */
		mark?: number;
		tone?: Tone;
		/** Small text under the bar, at its two ends. */
		start?: string;
		end?: string;
	}
	let { label, value, part, mark, tone, start, end }: Props = $props();
</script>

<div class={['fig', tone]}>
	<div class="line"><span class="grow">{label}</span><strong>{value}</strong></div>
	<div class="bar" aria-hidden="true"><i style:width="{Math.min(1, Math.max(0, part)) * 100}%"></i>{#if mark}<b style:left="{mark * 100}%"></b>{/if}</div>
	{#if start || end}<div class="line small"><span class="grow">{start}</span><span>{end}</span></div>{/if}
</div>

<style>
	.fig {
		padding: 8px 0;
	}
	.line {
		display: flex;
		align-items: baseline;
		gap: 12px;
		line-height: 22px;
	}
	strong {
		font-weight: 600;
	}
	.small {
		padding-top: 4px;
		line-height: 17px;
		color: var(--sec);
	}
	.bar {
		position: relative;
		height: 8px;
		margin-top: 6px;
		border-radius: 4px;
		background: var(--fill);
	}
	i {
		display: block;
		height: 100%;
		min-width: 2px;
		border-radius: 4px;
		background: var(--c, var(--ink));
	}
	b {
		position: absolute;
		top: -2px;
		bottom: -2px;
		width: 2px;
		background: var(--sec);
	}
	.warning {
		--c: var(--wait);
	}
	.bad {
		--c: var(--stop);
	}
	:is(.warning, .bad) strong {
		color: var(--c);
	}
</style>
