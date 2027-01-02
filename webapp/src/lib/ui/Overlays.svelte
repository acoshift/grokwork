<script lang="ts">
	import { dialogs } from './dialogs.svelte';
	import Icon from './Icon.svelte';
	let dialog: HTMLDialogElement;
	const c = $derived(dialogs.confirming);
	$effect(() => {
		if (c) dialog.showModal();
		else dialog.close();
	});
</script>

<dialog bind:this={dialog} role="alertdialog" aria-labelledby="alert-title" aria-describedby="alert-text" oncancel={() => c?.done(false)}>
	{#if c}
		<h2 id="alert-title">{c.title}</h2>
		<p id="alert-text">{c.message ?? ''}</p>
		<div class="buttons">
			<button type="button" onclick={() => c.done(false)}>Cancel</button>
			<!-- svelte-ignore a11y_autofocus -->
			<button type="button" class={['ok', { danger: c.danger }]} autofocus={!c.danger} onclick={() => c.done(true)}>{c.ok}</button>
		</div>
	{/if}
</dialog>

<!-- Popover keeps it above an open sheet. -->
<div class="live" aria-live="polite">
	{#if dialogs.toast}
		{#key dialogs.toast.n}
			<div class={['toast', { bad: dialogs.toast.bad }]} popover="manual" {@attach (el: HTMLElement) => el.showPopover()}>
				<span>{dialogs.toast.text}</span>
				<button type="button" aria-label="Dismiss" onclick={dialogs.hush}><Icon name="close" size={14} weight={2.4} /></button>
			</div>
		{/key}
	{/if}
</div>

<style>
	dialog {
		width: 320px;
		padding: 22px 16px 16px;
		border: 0;
		border-radius: 32px;
		background: var(--menu);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		color: var(--ink);
		box-shadow: var(--lift), 0 18px 50px rgba(0, 0, 0, 0.3);
	}
	dialog::backdrop {
		background: rgba(0, 0, 0, 0.32);
	}
	h2 {
		padding: 0 8px;
		font-size: 20px;
		line-height: 25px;
		font-weight: 700;
		letter-spacing: -0.01em;
	}
	p {
		margin: 6px 0 20px;
		padding: 0 8px;
		font-size: 15px;
		line-height: 20px;
		color: var(--sec);
	}
	.buttons {
		display: flex;
		gap: 8px;
	}
	.buttons button {
		flex: 1;
		min-height: 48px;
		padding: 4px 10px;
		border: 0;
		border-radius: 24px;
		background: var(--fill);
		font-size: 17px;
		font-weight: 600;
	}
	.buttons .ok {
		background: var(--tint);
		color: var(--inv);
	}
	.buttons .ok.danger {
		background: var(--fill);
		color: var(--stop);
	}
	.toast {
		position: fixed;
		inset: auto auto calc(104px + var(--safe-b)) 50%;
		translate: -50% 0;
		margin: 0;
		display: flex;
		align-items: center;
		gap: 10px;
		width: max-content;
		max-width: min(520px, calc(100vw - 32px));
		padding: 8px 8px 8px 20px;
		border: 0;
		border-radius: 26px;
		background: var(--tint);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		color: var(--inv);
		font-size: 15px;
		line-height: 20px;
		box-shadow: 0 8px 30px rgba(0, 0, 0, 0.25);
		overflow-wrap: anywhere;
	}
	.toast.bad {
		background: light-dark(#a11720, #ff8d86);
		color: light-dark(#fff, #0b0b0d);
	}
	.toast button {
		display: flex;
		padding: 11px;
		border: 0;
		background: none;
	}
	:global([data-ui='mac']) dialog {
		border-radius: 26px;
	}
	:global([data-ui='mac']) h2 {
		font-size: 17px;
		line-height: 22px;
	}
	:global([data-ui='mac']) p {
		font-size: 14px;
	}
	:global([data-ui='mac']) .buttons button {
		min-height: 36px;
		border-radius: 18px;
		font-size: 14px;
	}
	:global([data-ui='mac']) .toast {
		bottom: 32px;
		font-size: 14px;
	}
	:global([data-ui='mac']) .toast button {
		padding: 7px;
	}
</style>
