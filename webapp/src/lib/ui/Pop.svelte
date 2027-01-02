<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';
	// A pop-up button: the current choice on a real <select>, so every platform
	// shows its own picker.
	interface Props {
		label: string;
		options: (string | { value: string; label: string })[];
		value: string;
		onpick: (v: string) => void;
		disabled?: boolean;
		/** Shown in place of the choice and its sign, without the button's look. */
		children?: Snippet;
	}
	let { label, options, value, onpick, disabled, children }: Props = $props();
	const all = $derived(options.map((o) => (typeof o === 'string' ? { value: o, label: o } : o)));
	const shown = $derived(all.some((o) => o.value === value) ? all : [{ value, label: value || label }, ...all]);
	const text = $derived(shown.find((o) => o.value === value)?.label);
</script>

<label class={['pop', { bare: children }]}>
	{#if children}{@render children()}{:else}
		<span class="trunc" aria-hidden="true">{text}</span>
		<Icon name="updown" size={12} weight={2.2} />
	{/if}
	<select aria-label={label} {value} {disabled} onchange={(ev) => onpick(ev.currentTarget.value)}>
		{#each shown as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
	</select>
</label>

<style>
	.pop {
		position: relative;
		display: inline-flex;
		align-items: center;
		gap: 7px;
		flex: none;
		max-width: 240px;
		height: 44px;
		padding: 0 14px 0 17px;
		border-radius: 22px;
		background: var(--fill);
		font-size: 15px;
		font-weight: 600;
	}
	.bare {
		max-width: 100%;
		padding: 0;
		background: none;
	}
	.pop:focus-within {
		outline: 3px solid color-mix(in srgb, var(--run) 65%, transparent);
	}
	select {
		position: absolute;
		inset: 0;
		width: 100%;
		opacity: 0;
		font-size: 16px;
		cursor: pointer;
	}
	:global([data-ui='mac']) .pop {
		height: 36px;
		padding: 0 12px 0 15px;
		border-radius: 18px;
		background: var(--glass);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		box-shadow: var(--lift);
		font-size: 14px;
	}
</style>
