<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	interface Props {
		title?: string;
		icon?: IconName;
		sub?: string;
		/** Text at the end of the line. */
		trail?: string;
		href?: string;
		external?: boolean;
		onclick?: () => void;
		danger?: boolean;
		bold?: boolean;
		mono?: boolean;
		selected?: boolean;
		meta?: Snippet;
		end?: Snippet;
		children?: Snippet;
	}
	let { title, icon, sub, trail, href, external, onclick, danger, bold, mono, selected, meta, end, children }: Props = $props();
</script>

{#snippet inner()}
	{#if icon}<span class="ic"><Icon name={icon} size={20} /></span>{/if}
	<span class="body">
		{#if title}<span class={['title', { bold, mono }]}>{title}</span>{/if}
		{#if sub}<span class="sub">{sub}</span>{/if}
		{#if meta}<span class="meta">{@render meta()}</span>{/if}
		{@render children?.()}
	</span>
	{#if trail}<span class="trail nums">{trail}</span>{/if}
{/snippet}

<!-- end holds its own controls, so it sits beside the link and never inside it. -->
<div class={['row', { danger, selected }]}>
	{#if href}
		<a class="hit" {href} target={external ? '_blank' : undefined} rel={external ? 'noopener noreferrer' : undefined} aria-current={selected ? 'true' : undefined}>
			{@render inner()}
			<span class="chev"><Icon name={external ? 'external' : 'chev'} size={14} weight={external ? 2 : 2.6} /></span>
		</a>
	{:else if onclick}
		<button type="button" class="hit" {onclick} aria-pressed={selected}>{@render inner()}</button>
	{:else}
		<div class="hit">{@render inner()}</div>
	{/if}
	{#if end}<div class="end">{@render end()}</div>{/if}
</div>

<style>
	.row {
		display: flex;
		align-items: center;
	}
	.row + :global(.row) {
		border-top: 0.5px solid var(--line);
	}
	.hit {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 12px;
		min-height: 46px;
		padding: 11px 16px;
		border: 0;
		background: none;
		text-align: left;
		text-decoration: none;
		color: inherit;
	}
	.end {
		display: flex;
		align-items: center;
		gap: 8px;
		padding-right: 12px;
	}
	.body {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}
	.title {
		overflow-wrap: anywhere;
	}
	.bold {
		font-weight: 600;
	}
	.sub {
		font-size: 15px;
		color: var(--sec);
		overflow-wrap: anywhere;
	}
	.meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px 8px;
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	.trail {
		color: var(--sec);
		white-space: nowrap;
	}
	.chev {
		display: flex;
		color: var(--ter);
	}
	.danger {
		color: var(--red);
	}
	.selected {
		background: var(--sel);
	}
	.ic {
		display: flex;
	}
	a.hit:active,
	button.hit:active {
		background: var(--fill);
	}
	:global([data-ui='pad']) .hit {
		min-height: 42px;
	}
	:global([data-ui='pad']) .sub {
		font-size: 13px;
	}
	:global([data-ui='mac']) .hit {
		min-height: 32px;
		padding: 7px 0;
		gap: 8px;
	}
	:global([data-ui='mac']) .end {
		padding-right: 0;
	}
	:global([data-ui='mac']) .sub,
	:global([data-ui='mac']) .meta {
		font-size: 12px;
	}
	:global([data-ui='mac']) .body {
		gap: 2px;
	}
	@media (hover: hover) {
		:global([data-ui='mac']) a.hit:hover .title {
			text-decoration: underline;
			text-underline-offset: 2px;
		}
	}
</style>
