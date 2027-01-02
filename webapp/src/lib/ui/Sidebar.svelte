<script lang="ts">
	import { page } from '$app/state';
	import { device } from '#lib/device.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { here, to } from '#lib/nav.ts';
	import Avatar from './Avatar.svelte';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	import Mark from './Mark.svelte';
	import SidebarProject from './SidebarProject.svelte';
	import { shell } from './shell.svelte';

	const at = $derived(here());
	const project = $derived((page.params as Record<string, string | undefined>).project ?? page.url.searchParams.get('project') ?? '');
	const inProject = $derived(at.startsWith('/projects/'));
	const projects = $derived(shell.projects?.data?.projects ?? []);
	const active = $derived(projects.filter((p) => !p.inactive));
	const inactive = $derived(projects.filter((p) => p.inactive));
	// The pages that a tablet lists under More.
	const under = ['/more', '/reviews', '/deploys', '/spend', '/weekly', '/worktrees', '/audit'];
	const count = (n = 0) => (n ? String(n) : '');
	const on = (p: string) => {
		if (inProject) return false;
		if (p === '/more') return under.includes(at);
		return at === p || (p !== '/' && at.startsWith(p + '/')) || (p === '/inbox' && at.startsWith('/messages/'));
	};
</script>

{#snippet item(p: string, icon: IconName | '', label: string, note = '')}
	<a href={to(p)} class="item" aria-current={on(p) ? 'page' : undefined}>
		{#if icon}<Icon name={icon} size={device.mac ? 16 : 21} weight={1.7} />{/if}<span class="grow">{label}</span>
		{#if note}<span class="note">{note}</span>{/if}
	</a>
{/snippet}

{#if shell.narrow && shell.sidebar}
	<button type="button" class="scrim" aria-label="Hide sidebar" onclick={() => (shell.sidebar = false)}></button>
{/if}
<nav class={['side', 'glass', { over: shell.narrow, shown: shell.sidebar }]} aria-label="Main" inert={shell.narrow && !shell.sidebar}>
	<a class="brand" href={to('/')}>{#if device.mac}<Mark size={22} />{/if}Grok Work</a>
	<div class="list">
		{@render item('/search', 'search', 'Search', device.mac ? '⌘K' : '')}
		{@render item('/today', 'today', 'Today')}
		{@render item('/inbox', 'inbox', 'Inbox', count(shell.unread))}
		{#if device.mac}
			<h2>All projects</h2>
			{@render item('/running', '', 'Running', count(shell.running))}
			{@render item('/sessions', '', 'Sessions')}
			{@render item('/cases', '', 'Cases', count(shell.counts?.data?.casesOpen))}
			{@render item('/ship', '', 'Ship', count(shell.openPRs))}
			{@render item('/reviews', '', 'Reviews', count(shell.counts?.data?.reviewsWaiting))}
			{@render item('/deploys', '', 'Deploys')}
			{@render item('/spend', '', 'Spend')}
			{@render item('/weekly', '', 'Weekly summary')}
			{@render item('/worktrees', '', 'Worktrees')}
			{#if me.isAdmin}{@render item('/audit', '', 'Audit log')}{/if}
		{:else}
			{@render item('/', 'projects', 'Projects')}
			{@render item('/running', 'play', 'Running', count(shell.running))}
			{@render item('/sessions', 'sessions', 'Sessions')}
			{@render item('/ship', 'check', 'Ship', count(shell.openPRs))}
			{@render item('/cases', 'folder', 'Cases', count(shell.counts?.data?.casesOpen))}
			{@render item('/more', 'more', 'More')}
		{/if}
		<h2>Projects</h2>
		{#each active as p (p.name)}
			<SidebarProject {p} current={inProject && project === p.name} />
		{/each}
		{#if inactive.length}
			<h2>Inactive projects</h2>
			{#each inactive as p (p.name)}
				<SidebarProject {p} current={inProject && project === p.name} />
			{/each}
		{/if}
	</div>
	<div class="foot">
		<a class="item" href={to('/account')} aria-current={on('/account') ? 'page' : undefined}>
			<Avatar id={me.id} name={me.who?.displayName} size={device.mac ? 24 : 28} />
			<span class="grow trunc">{me.who?.displayName || 'Account'}</span>
		</a>
		{#if me.isAdmin}
			<a class="item gear" href={to('/config')} aria-label="Config" title="Config" aria-current={on('/config') ? 'page' : undefined}><Icon name="config" size={device.mac ? 16 : 20} weight={1.7} /></a>
		{/if}
	</div>
</nav>

<style>
	.side {
		flex: none;
		display: flex;
		flex-direction: column;
		width: 250px;
		margin: calc(12px + var(--safe-t)) 0 calc(12px + var(--safe-b)) 12px;
		border-radius: 32px;
		z-index: 8;
	}
	.brand {
		flex: none;
		display: flex;
		align-items: center;
		gap: 9px;
		padding: 18px 24px 8px;
		font-size: 20px;
		line-height: 25px;
		font-weight: 700;
		letter-spacing: -0.01em;
		text-decoration: none;
	}
	.list {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		padding: 0 12px 8px;
		scrollbar-width: none;
	}
	h2 {
		padding: 18px 14px 6px;
		font-size: 13px;
		line-height: 17px;
		font-weight: 600;
		color: var(--sec);
	}
	.side :global(.item) {
		display: flex;
		align-items: center;
		gap: 12px;
		width: 100%;
		min-height: 46px;
		padding: 0 14px;
		border: 0;
		border-radius: 23px;
		background: none;
		text-align: left;
		text-decoration: none;
	}
	.side :global(.item[aria-current='page']) {
		background: var(--pick);
		font-weight: 600;
	}
	.side :global(.note) {
		font-size: 15px;
		font-weight: 400;
		color: var(--sec);
	}
	@media (hover: hover) {
		.side :global(.item:not([aria-current]):hover) {
			background: color-mix(in srgb, var(--pick) 50%, transparent);
		}
	}
	.foot {
		flex: none;
		display: flex;
		gap: 2px;
		padding: 6px 12px 12px;
	}
	.foot .gear {
		width: auto;
	}
	.over {
		position: absolute;
		inset: 0 auto 0 0;
		translate: calc(-100% - 20px) 0;
		transition: translate 0.22s cubic-bezier(0.2, 0.8, 0.2, 1);
		background: var(--menu);
	}
	.over.shown {
		translate: 0 0;
	}
	.scrim {
		position: absolute;
		inset: 0;
		z-index: 7;
		border: 0;
		background: rgba(0, 0, 0, 0.2);
	}
	:global([data-ui='mac']) .side {
		width: 228px;
		margin: 10px 0 10px 10px;
		border-radius: 26px;
	}
	/* Nothing scrolls under it on the Mac, so the glass needs a color to be seen. */
	:global([data-ui='mac']) .side:not(.over) {
		background: color-mix(in srgb, var(--fill) 80%, var(--glass));
	}
	:global([data-ui='mac']) .brand {
		padding: 16px 20px 8px;
		font-size: 15px;
		line-height: 22px;
	}
	:global([data-ui='mac']) .list {
		padding: 0 10px 8px;
	}
	:global([data-ui='mac']) h2 {
		padding: 14px 10px 4px;
	}
	:global([data-ui='mac']) .side :global(.item) {
		min-height: 32px;
		gap: 9px;
		padding: 0 10px;
		border-radius: 16px;
	}
	:global([data-ui='mac']) .side :global(.note) {
		font-size: 13px;
	}
	:global([data-ui='mac']) .foot {
		padding: 6px 10px 10px;
	}
</style>
