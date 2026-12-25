<script lang="ts">
	import Icon from './Icon.svelte';
	// A pop-up button: the current choice on a real <select>, so every platform
	// shows its own picker.
	interface Props {
		label: string;
		options: (string | { value: string; label: string })[];
		value: string;
		onpick: (v: string) => void;
	}
	let { label, options, value, onpick }: Props = $props();
	const all = $derived(options.map((o) => (typeof o === 'string' ? { value: o, label: o } : o)));
	const shown = $derived(all.some((o) => o.value === value) ? all : [{ value, label: value || label }, ...all]);
	const text = $derived(shown.find((o) => o.value === value)?.label);
</script>

<label class="pop">
	<span class="trunc" aria-hidden="true">{text}</span>
	<Icon name="updown" size={12} weight={2.2} />
	<select aria-label={label} {value} onchange={(ev) => onpick(ev.currentTarget.value)}>
		{#each shown as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
	</select>
</label>

<style>
	.pop {
		position: relative;
		display: inline-flex;
		align-items: center;
		gap: 6px;
		flex: none;
		max-width: 220px;
		height: 36px;
		padding: 0 12px 0 14px;
		border-radius: 99px;
		background: var(--fill);
		font-size: 14px;
	}
	.pop:focus-within {
		outline: 3px solid color-mix(in srgb, var(--blue) 65%, transparent);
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
		height: 28px;
		padding: 0 7px 0 10px;
		border-radius: 8px;
		background: var(--ctl);
		box-shadow:
			0 0 0 0.5px var(--line),
			0 0.5px 1px rgba(0, 0, 0, 0.08);
		font-size: 13px;
	}
</style>
