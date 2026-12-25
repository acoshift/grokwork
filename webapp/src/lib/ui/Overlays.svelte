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
			<button type="button" onclick={() => c.done(false)}>Not now</button>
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
		width: 300px;
		padding: 20px 16px 16px;
		border: 0;
		border-radius: 26px;
		text-align: center;
		background: var(--menu);
		color: var(--ink);
		box-shadow:
			0 0 0 0.5px var(--line),
			0 18px 50px rgba(0, 0, 0, 0.3);
	}
	dialog::backdrop {
		background: rgba(0, 0, 0, 0.25);
	}
	h2 {
		font-size: 17px;
		font-weight: 700;
	}
	p {
		margin: 6px 0 18px;
		font-size: 14px;
		line-height: 19px;
	}
	.buttons {
		display: flex;
		gap: 8px;
	}
	.buttons button {
		flex: 1;
		min-height: 44px;
		padding: 4px 10px;
		border: 0;
		border-radius: 99px;
		background: var(--fill);
	}
	.buttons .ok {
		background: var(--ink);
		color: var(--onink);
		font-weight: 600;
	}
	.buttons .ok.danger {
		background: var(--fill);
		color: var(--red);
	}
	.toast {
		position: fixed;
		inset: auto auto calc(100px + var(--safe-b)) 50%;
		translate: -50% 0;
		margin: 0;
		display: flex;
		align-items: center;
		gap: 10px;
		width: max-content;
		max-width: min(520px, calc(100vw - 32px));
		padding: 10px 10px 10px 18px;
		border: 0;
		border-radius: 24px;
		background: var(--ink);
		color: var(--onink);
		font-size: 14px;
		box-shadow: 0 8px 30px rgba(0, 0, 0, 0.25);
		overflow-wrap: anywhere;
	}
	.toast.bad {
		background: light-dark(#a11720, #ff8d86);
		color: light-dark(#fff, #1c1c1c);
	}
	.toast button {
		display: flex;
		padding: 8px;
		border: 0;
		background: none;
	}
	:global([data-ui='mac']) dialog {
		border-radius: 14px;
	}
	:global([data-ui='mac']) h2 {
		font-size: 13px;
	}
	:global([data-ui='mac']) p {
		font-size: 11px;
		line-height: 15px;
	}
	:global([data-ui='mac']) .buttons button {
		min-height: 28px;
		border-radius: 7px;
	}
	:global([data-ui='mac']) .toast {
		bottom: 40px;
		border-radius: 10px;
		font-size: 13px;
		padding: 7px 6px 7px 14px;
	}
</style>
