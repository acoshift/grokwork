<script lang="ts">
	import { tick } from 'svelte';
	let { label, checked = $bindable(false), help, onchange }: { label: string; checked?: boolean; help?: string; onchange?: () => void } = $props();
	// The switch shows the real state, also when the page asks first or refuses the change.
	async function change(ev: Event & { currentTarget: HTMLInputElement }) {
		const input = ev.currentTarget;
		checked = input.checked;
		onchange?.();
		await tick();
		input.checked = checked;
	}
</script>

<label class="toggle">
	<span class="text"><span>{label}</span>{#if help}<span class="help">{help}</span>{/if}</span>
	<input type="checkbox" role="switch" {checked} onchange={change} />
</label>

<style>
	.toggle {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		min-height: 44px;
	}
	.text {
		display: flex;
		flex-direction: column;
		gap: 1px;
		font-weight: 500;
	}
	.help {
		font-size: var(--sub);
		line-height: 20px;
		font-weight: 400;
		color: var(--sec);
	}
	input {
		appearance: none;
		position: relative;
		flex: none;
		width: 58px;
		height: 30px;
		margin: 0;
		border-radius: 15px;
		background: var(--off);
		cursor: pointer;
		transition: background 0.15s;
	}
	input::after {
		content: '';
		position: absolute;
		top: 2px;
		left: 2px;
		width: 34px;
		height: 26px;
		border-radius: 13px;
		background: #fff;
		transition: translate 0.15s;
	}
	input:checked {
		background: light-dark(#0e6f2b, #2fae55);
	}
	input:checked::after {
		translate: 20px 0;
	}
	:global([data-ui='mac']) .toggle {
		min-height: 32px;
	}
	:global([data-ui='mac']) .help {
		line-height: 18px;
	}
	:global([data-ui='mac']) input {
		width: 44px;
		height: 24px;
	}
	:global([data-ui='mac']) input::after {
		width: 26px;
		height: 20px;
	}
	:global([data-ui='mac']) input:checked::after {
		translate: 14px 0;
	}
</style>
