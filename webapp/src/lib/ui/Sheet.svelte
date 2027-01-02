<script lang="ts">
	import type { Snippet } from 'svelte';
	import Btn from './Btn.svelte';
	// A form over the page: from the bottom on a phone, centred elsewhere.
	interface Props {
		title: string;
		open?: boolean;
		/** In place of the title, for a box to write one message in. It sits on the phone's
		 * keyboard, and a tap beside it closes it, so what is typed has to be kept. */
		head?: Snippet;
		children: Snippet;
		footer?: Snippet;
	}
	let { title, open = $bindable(false), head, children, footer }: Props = $props();
	let dialog = $state<HTMLDialogElement>();
	$effect(() => {
		if (open) dialog?.showModal();
		else dialog?.close();
	});

	// A keyboard covers the page without making it smaller, so only the visual viewport
	// says where the free part of the screen ends.
	$effect(() => {
		const v = visualViewport;
		if (!head || !open || !v) return;
		const place = () => {
			if (!dialog) return;
			const keys = document.documentElement.clientHeight - v.height > 120;
			dialog.style.setProperty('--end', `${v.offsetTop + v.height}px`);
			dialog.style.setProperty('--room', `${v.height}px`);
			dialog.style.setProperty('--gap', keys ? '10px' : '');
		};
		place();
		v.addEventListener('resize', place);
		v.addEventListener('scroll', place);
		return () => {
			v.removeEventListener('resize', place);
			v.removeEventListener('scroll', place);
		};
	});
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={dialog} class={{ small: head }} onclose={() => (open = false)} onclick={(ev) => { if (head && ev.target === dialog) open = false; }} aria-label={title}>
	{#if open}
		<header>
			{#if head}
				{@render head()}
				<button type="button" class="sr" onclick={() => (open = false)}>Close</button>
			{:else}
				<h2>{title}</h2>
				<Btn icon="close" label="Close" onclick={() => (open = false)} />
			{/if}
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
		flex-wrap: wrap;
		gap: 10px;
		padding: 8px 16px 16px;
	}
	footer > :global(.btn) {
		flex: 1;
		min-height: 50px;
		border-radius: 25px;
		font-size: 17px;
	}
	/* Hangs from the end of what the keyboard leaves free. */
	.small {
		inset: auto;
		top: calc(var(--end) - var(--gap, max(10px, calc(var(--safe-b) - 14px))));
		max-height: calc(var(--room) - 20px - var(--safe-t));
		margin: 0 10px;
		transform: translateY(-100%);
		border-radius: 28px;
	}
	.small::backdrop {
		background: rgba(0, 0, 0, 0.22);
	}
	.small header {
		padding: 4px 16px 0;
	}
	.small .body {
		padding: 0 16px 10px;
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
