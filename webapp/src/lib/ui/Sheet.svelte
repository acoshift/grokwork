<script lang="ts">
	import type { Snippet } from 'svelte';
	import Btn from './Btn.svelte';
	// A form over the page: from the bottom on a phone, centred elsewhere.
	let { title, open = $bindable(false), children, footer }: { title: string; open?: boolean; children: Snippet; footer?: Snippet } = $props();
	let dialog = $state<HTMLDialogElement>();
	$effect(() => {
		if (open) dialog?.showModal();
		else dialog?.close();
	});
</script>

<dialog bind:this={dialog} onclose={() => (open = false)} aria-label={title}>
	{#if open}
		<header>
			<h2>{title}</h2>
			<Btn icon="close" label="Close" onclick={() => (open = false)} />
		</header>
		<div class="body">{@render children()}</div>
		{#if footer}<footer>{@render footer()}</footer>{/if}
	{/if}
</dialog>

<style>
	dialog {
		width: calc(100% - 20px);
		max-width: 100%;
		max-height: calc(100dvh - 40px - var(--safe-t));
		margin: auto 10px max(10px, calc(var(--safe-b) - 14px));
		padding: 0;
		border: 0;
		border-radius: 36px;
		background: var(--menu);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		color: var(--ink);
		box-shadow: var(--lift), 0 10px 50px rgba(0, 0, 0, 0.3);
	}
	dialog[open] {
		display: flex;
		flex-direction: column;
		animation: up 0.25s cubic-bezier(0.2, 0.8, 0.2, 1);
	}
	dialog::backdrop {
		background: rgba(0, 0, 0, 0.32);
	}
	@keyframes up {
		from {
			translate: 0 40%;
			opacity: 0;
		}
	}
	header {
		display: flex;
		align-items: center;
		gap: 12px;
		padding: 14px 14px 6px 24px;
	}
	h2 {
		flex: 1;
		font-size: 22px;
		line-height: 28px;
		font-weight: 700;
		letter-spacing: -0.01em;
	}
	.body {
		display: flex;
		flex-direction: column;
		gap: 18px;
		padding: 6px 24px 20px;
		overflow-y: auto;
	}
	footer {
		display: flex;
		gap: 10px;
		padding: 8px 16px 16px;
	}
	footer > :global(.btn) {
		flex: 1;
		min-height: 50px;
		border-radius: 25px;
		font-size: 17px;
	}
	:global([data-ui='pad']) dialog,
	:global([data-ui='mac']) dialog {
		width: 540px;
		margin: auto;
	}
	:global([data-ui='mac']) dialog {
		border-radius: 28px;
	}
	:global([data-ui='mac']) h2 {
		font-size: 20px;
		line-height: 26px;
	}
	:global([data-ui='mac']) dialog[open] {
		animation-duration: 0.15s;
	}
	:global([data-ui='mac']) .body {
		gap: 14px;
	}
	:global([data-ui='mac']) footer {
		justify-content: flex-end;
	}
	:global([data-ui='mac']) footer > :global(.btn) {
		flex: none;
		min-height: 36px;
		padding: 0 20px;
		border-radius: 18px;
		font-size: 14px;
	}
</style>
