<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { Work } from '#lib/slashes.ts';
	import type { Tone } from '#lib/format.ts';
	import Slashes from './Slashes.svelte';
	import Status from './Status.svelte';
	// One piece of work in a list: a session, a pull request, a case, a run. Two lines on
	// touch, and one line in columns on the Mac when there is room.
	interface Props {
		title: string;
		href?: string;
		/** The slashes and the status, from slashes.ts. */
		work?: Work;
		/** Without work: the status alone. */
		status?: string;
		tone?: Tone;
		/** More about the status, such as the number of findings. */
		note?: string;
		where?: string;
		who?: string;
		when?: string;
		/** A list beside its detail pane: no lines, and the picked row is filled. */
		side?: boolean;
		selected?: boolean;
		/** One button, on the Mac only. The record's page has it everywhere. */
		action?: Snippet;
		onclick?: (ev: MouseEvent) => void;
	}
	let { title, href, work, status, tone, note, where, who, when, side, selected, action, onclick }: Props = $props();
	const text = $derived(work?.text ?? status);
</script>

<div class={['work', 'row', { side, selected, plain: !work }]}>
	<div class="in">
		<svelte:element this={href ? 'a' : 'span'} class="title" {href} {onclick} role={href ? undefined : 'presentation'} aria-current={selected ? 'true' : undefined}>{title}</svelte:element>
		<span class="sub facts">
			<span class="status c-status"><Status {text} as={work?.tone ?? tone} />{#if note}<span class="note">{note}</span>{/if}</span>
			<span class="c-where">{where}</span>
			<span class="c-who">{who}</span>
			<span class="c-when">{when}</span>
		</span>
		{#if work}<span class="steps"><Slashes steps={work.steps} /></span>{/if}
		{#if action}<span class="act">{@render action()}</span>{/if}
	</div>
</div>

<style>
	.work {
		container-type: inline-size;
	}
	.work + :global(.row) {
		border-top: 1px solid var(--line);
	}
	.in {
		position: relative;
		display: grid;
		grid-template: 'title steps' auto 'sub steps' auto / minmax(0, 1fr) auto;
		column-gap: 14px;
		row-gap: 1px;
		padding: 12px var(--bleed) 12px 0;
	}
	.title {
		grid-area: title;
		font-weight: 500;
		line-height: 22px;
		text-decoration: none;
		overflow-wrap: anywhere;
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 3;
		line-clamp: 3;
		overflow: hidden;
		color: inherit;
	}
	/* The whole row opens it, and its name is the link. */
	a.title::after {
		content: '';
		position: absolute;
		inset: 0;
	}
	a.title:focus-visible {
		outline: 0;
	}
	.in:has(a.title:focus-visible) {
		outline: 3px solid color-mix(in srgb, var(--run) 65%, transparent);
		outline-offset: -3px;
		border-radius: 10px;
	}
	.in:has(a.title:active) {
		background: var(--fill);
	}
	.work:not(.side) .in:has(a.title:active) {
		box-shadow: -14px 0 0 var(--fill);
	}
	.sub {
		grid-area: sub;
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
		overflow-wrap: anywhere;
	}
	.c-status:not(:has(.status)) {
		display: none;
	}
	.note {
		margin-left: 0.4em;
	}
	.steps {
		grid-area: steps;
		padding-top: 4px;
		line-height: 0;
	}
	.act {
		display: none;
		position: relative;
	}
	.side {
		border: 0 !important;
	}
	.side .in {
		padding: 10px 14px;
		border-radius: 18px;
	}
	.side .title {
		font-size: 15px;
		line-height: 20px;
	}
	.side.selected .in {
		background: var(--fill);
	}
	:global([data-ui='mac']) .in {
		padding-block: 9px;
	}
	:global([data-ui='mac']) :is(.title, .sub) {
		line-height: 19px;
	}
	:global([data-ui='mac']) .side .in {
		border-radius: 16px;
	}
	:global([data-ui='mac']) .side .title {
		font-size: 14px;
	}
	@media (hover: hover) {
		.work:not(.side) .in:has(a.title:hover) .title {
			text-decoration: underline;
			text-underline-offset: 3px;
		}
		.side:not(.selected) .in:hover {
			background: color-mix(in srgb, var(--fill) 60%, transparent);
		}
	}
	@container (min-width: 720px) {
		:global([data-ui='mac']) .work:not(.side) .in {
			grid-template: none / 46px minmax(0, 40fr) minmax(0, 20fr) minmax(0, 12fr) minmax(0, 8fr) minmax(0, 10fr) 92px;
			align-items: center;
			min-height: 44px;
			padding-block: 4px;
		}
		:global([data-ui='mac']) .work:not(.side) .sub {
			display: contents;
		}
		:global([data-ui='mac']) .work:not(.side) .sub > :global(*)::after {
			content: none;
		}
		:global([data-ui='mac']) .work:not(.side) :is(.title, .sub > *) {
			grid-row: 1;
			display: block;
			overflow: hidden;
			text-overflow: ellipsis;
			white-space: nowrap;
			font-size: 14px;
			line-height: 20px;
		}
		:global([data-ui='mac']) .work:not(.side) .title {
			grid-column: 2;
		}
		/* Without slashes the title begins at the edge, and the columns stay in line with other lists. */
		:global([data-ui='mac']) .work.plain:not(.side) .title {
			grid-column: 1 / 3;
		}
		:global([data-ui='mac']) .work:not(.side) .steps {
			grid-area: 1 / 1;
			padding: 0;
		}
		:global([data-ui='mac']) .work:not(.side) .c-status {
			grid-column: 3;
		}
		:global([data-ui='mac']) .work:not(.side) .c-where {
			grid-column: 4;
		}
		:global([data-ui='mac']) .work:not(.side) .c-who {
			grid-column: 5;
		}
		:global([data-ui='mac']) .work:not(.side) .c-when {
			grid-column: 6;
		}
		:global([data-ui='mac']) .work:not(.side) .act {
			grid-area: 1 / 7;
			display: flex;
			justify-content: flex-end;
		}
	}
</style>
