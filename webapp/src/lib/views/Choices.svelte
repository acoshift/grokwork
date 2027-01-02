<script lang="ts">
	import { Icon } from '#lib/ui/index.ts';
	// One choice of a few, each with a line that explains it.
	let { label, options, value = $bindable() }: { label: string; options: { value: string; label: string; help?: string }[]; value: string } = $props();
	const id = $props.id();
</script>

<fieldset>
	<legend>{label}</legend>
	{#each options as o (o.value)}
		<label>
			<span class="text"><span class="name">{o.label}</span>{#if o.help}<span class="help">{o.help}</span>{/if}</span>
			<input class="sr" type="radio" name={id} value={o.value} bind:group={value} />
			<span class="tick">{#if o.value === value}<Icon name="check" size={15} weight={2.6} />{/if}</span>
		</label>
	{/each}
</fieldset>

<style>
	fieldset {
		min-width: 0;
		margin: 0;
		padding: 0;
		border: 0;
	}
	legend {
		padding: 0;
		font-size: 15px;
		line-height: 20px;
		font-weight: 600;
	}
	label {
		position: relative;
		display: flex;
		align-items: center;
		gap: 14px;
		min-height: 46px;
		padding: 11px 0;
		cursor: pointer;
	}
	label + label {
		border-top: 1px solid var(--line);
	}
	.text {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
	}
	.name {
		line-height: 22px;
		font-weight: 500;
	}
	.help {
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
	}
	.tick {
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
		width: 24px;
		height: 24px;
		border-radius: 12px;
		box-shadow: inset 0 0 0 1.5px var(--off);
	}
	input:checked + .tick {
		background: var(--ink);
		color: var(--inv);
		box-shadow: none;
	}
	label:focus-within:has(:focus-visible) {
		outline: 3px solid color-mix(in srgb, var(--run) 65%, transparent);
		border-radius: 10px;
	}
	:global([data-ui='mac']) legend {
		font-size: 14px;
	}
	:global([data-ui='mac']) label {
		min-height: 40px;
		padding: 7px 0;
	}
	:global([data-ui='mac']) :is(.name, .help) {
		line-height: 19px;
	}
	:global([data-ui='mac']) .tick {
		scale: 0.84;
	}
</style>
