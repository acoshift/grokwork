<script lang="ts">
	let { label, checked = $bindable(false), help, onchange }: { label: string; checked?: boolean; help?: string; onchange?: () => void } = $props();
</script>

<label class="toggle">
	<span class="text"><span>{label}</span>{#if help}<span class="help">{help}</span>{/if}</span>
	<input type="checkbox" role="switch" bind:checked {onchange} />
</label>

<style>
	.toggle {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		min-height: 31px;
	}
	.text {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}
	.help {
		font-size: 12px;
		line-height: 16px;
		color: var(--sec);
	}
	input {
		appearance: none;
		position: relative;
		flex: none;
		width: 51px;
		height: 31px;
		margin: 0;
		border-radius: 99px;
		background: light-dark(rgba(118, 118, 128, 0.34), rgba(118, 118, 128, 0.5));
		cursor: pointer;
		transition: background 0.15s;
	}
	input::after {
		content: '';
		position: absolute;
		top: 2px;
		left: 2px;
		width: 27px;
		height: 27px;
		border-radius: 50%;
		background: #fff;
		box-shadow: 0 1px 4px rgba(0, 0, 0, 0.25);
		transition: translate 0.15s;
	}
	input:checked {
		background: light-dark(#248a3d, #30d158);
	}
	input:checked::after {
		translate: 20px 0;
	}
	:global([data-ui='mac']) .toggle {
		min-height: 22px;
		justify-content: flex-start;
		flex-direction: row-reverse;
		gap: 9px;
	}
	:global([data-ui='mac']) .text {
		flex: 1;
	}
	:global([data-ui='mac']) .help {
		font-size: 11px;
		line-height: 15px;
	}
	:global([data-ui='mac']) input {
		width: 30px;
		height: 18px;
	}
	:global([data-ui='mac']) input::after {
		width: 14px;
		height: 14px;
	}
	:global([data-ui='mac']) input:checked::after {
		translate: 12px 0;
	}
</style>
