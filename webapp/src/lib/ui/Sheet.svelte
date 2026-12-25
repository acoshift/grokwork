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
		width: 100%;
		max-width: 100%;
		max-height: calc(100dvh - 40px);
		margin: auto 0 0;
		padding: 0;
		border: 0;
		border-radius: 28px 28px 0 0;
		background: var(--bg);
		color: var(--ink);
		box-shadow: 0 10px 50px rgba(0, 0, 0, 0.3);
	}
	dialog[open] {
		display: flex;
		flex-direction: column;
		animation: up 0.25s cubic-bezier(0.2, 0.8, 0.2, 1);
	}
	dialog::backdrop {
		background: rgba(0, 0, 0, 0.3);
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
		padding: 16px 16px 8px 20px;
	}
	h2 {
		flex: 1;
		font-size: 20px;
		font-weight: 700;
	}
	.body {
		display: flex;
		flex-direction: column;
		gap: 16px;
		padding: 8px 20px 20px;
		overflow-y: auto;
	}
	footer {
		display: flex;
		justify-content: flex-end;
		gap: 8px;
		padding: 12px 20px calc(16px + var(--safe-b));
		border-top: 0.5px solid var(--line);
	}
	:global([data-ui='pad']) dialog,
	:global([data-ui='mac']) dialog {
		width: 520px;
		margin: auto;
		border-radius: 20px;
	}
	:global([data-ui='mac']) dialog {
		border-radius: 12px;
		background: light-dark(#f6f6f7, #2a2a2c);
		box-shadow:
			0 0 0 0.5px var(--line),
			0 20px 60px rgba(0, 0, 0, 0.35);
	}
	:global([data-ui='mac']) h2 {
		font-size: 15px;
	}
	:global([data-ui='mac']) dialog[open] {
		animation-duration: 0.15s;
	}
	:global([data-ui='mac']) .body {
		gap: 12px;
	}
</style>
