<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
	import { Icon, Pop } from '#lib/ui/index.ts';
	// The branch that a page about code shows. An icon in the header on touch, where the
	// subtitle says which one it is, and a button with its name on the Mac.
	let { label, options, value, onpick }: { label: string; options: (string | { value: string; label: string })[]; value: string; onpick: (v: string) => void } = $props();
	const all = $derived(options.map((o) => (typeof o === 'string' ? { value: o, label: o } : o)));
	const shown = $derived(all.some((o) => o.value === value) ? all : [{ value, label: value || label }, ...all]);
</script>

{#if device.mac}<Pop {label} options={shown} {value} {onpick} />
{:else}
	<label title={label}>
		<Icon name="worktrees" size={21} />
		<select aria-label={label} {value} onchange={(ev) => onpick(ev.currentTarget.value)}>
			{#each shown as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
		</select>
	</label>
{/if}

<style>
	label {
		position: relative;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 44px;
		height: 44px;
		border-radius: 22px;
	}
	label:focus-within {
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
</style>
