<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { Tone } from '#lib/format.ts';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	import Status from './Status.svelte';
	interface Props {
		title?: string;
		icon?: IconName;
		/** What stands at the left in place of an icon: somebody's picture. */
		lead?: Snippet;
		sub?: string;
		/** A status in front of the second line, in its color. */
		status?: string;
		tone?: Tone;
		/** Text at the end of the line. */
		trail?: string;
		href?: string;
		external?: boolean;
		onclick?: () => void;
		danger?: boolean;
		bold?: boolean;
		mono?: boolean;
		selected?: boolean;
		/** Cuts a long second line after two. */
		clamp?: boolean;
		/** The second line as <Status> and <span>, which get commas between them. */
		meta?: Snippet;
		end?: Snippet;
		children?: Snippet;
	}
	let { title, icon, lead, sub, status, tone, trail, href, external, onclick, danger, bold, mono, selected, clamp, meta, end, children }: Props = $props();
</script>

{#snippet inner()}
	{#if icon}<span class="ic"><Icon name={icon} size={20} weight={1.7} /></span>{/if}
	{#if lead}<span class="lead">{@render lead()}</span>{/if}
	<span class="body">
		{#if title}<span class={['title', { bold, mono }]}>{title}</span>{/if}
		{#if sub || status}<span class={['sub facts', { clamp }]}><Status text={status} as={tone} /><span>{sub}</span></span>{/if}
		{#if meta}<span class="sub facts">{@render meta()}</span>{/if}
		{@render children?.()}
	</span>
	{#if trail}<span class="trail">{trail}</span>{/if}
{/snippet}

<!-- end holds its own controls, so it sits beside the link and never inside it. -->
<div class={['row', { danger, selected }]}>
	{#if href}
		<a class="hit" {href} target={external ? '_blank' : undefined} rel={external ? 'noopener noreferrer' : undefined} aria-current={selected ? 'true' : undefined}>
			{@render inner()}
			{#if external}<span class="ext"><Icon name="external" size={15} /></span>{/if}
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
		align-items: flex-start;
		padding-right: var(--bleed);
	}
	.row + :global(.row) {
		border-top: 1px solid var(--line);
	}
	.hit {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: flex-start;
		gap: 14px;
		min-height: 46px;
		padding: 12px 0;
		border: 0;
		background: none;
		text-align: left;
		text-decoration: none;
		color: inherit;
	}
	.end {
		display: flex;
		align-items: center;
		align-self: center;
		gap: 8px;
		min-height: 46px;
		padding: 6px 0 6px 12px;
	}
	.body {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 1px;
	}
	.title {
		line-height: 22px;
		font-weight: 500;
		overflow-wrap: anywhere;
	}
	.bold {
		font-weight: 700;
	}
	.sub {
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
		overflow-wrap: anywhere;
	}
	.clamp {
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
	}
	.trail {
		font-size: var(--sub);
		line-height: 22px;
		color: var(--sec);
		white-space: nowrap;
	}
	.ext {
		display: flex;
		padding-top: 4px;
		color: var(--sec);
	}
	.danger {
		color: var(--stop);
	}
	.selected .title {
		font-weight: 700;
	}
	.lead {
		display: flex;
	}
	/* One line beside a picture that is taller. */
	.lead + .body {
		align-self: center;
	}
	.ic {
		display: flex;
		padding-top: 1px;
	}
	a.hit:active .title,
	button.hit:active .title {
		opacity: 0.6;
	}
	:global([data-ui='mac']) .hit {
		min-height: 40px;
		padding: 10px 0;
	}
	:global([data-ui='mac']) .end {
		min-height: 40px;
	}
	:global([data-ui='mac']) :is(.title, .trail) {
		line-height: 20px;
	}
	:global([data-ui='mac']) .sub {
		line-height: 18px;
	}
	:global([data-ui='mac']) .ic {
		padding-top: 0;
	}
	@media (hover: hover) {
		a.hit:hover .title,
		button.hit:hover .title {
			text-decoration: underline;
			text-underline-offset: 3px;
		}
	}
</style>
