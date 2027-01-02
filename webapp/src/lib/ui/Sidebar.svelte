<script lang="ts">
	import { page } from '$app/state';
	import { device } from '#lib/device.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { here, to } from '#lib/nav.ts';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	import SidebarProject from './SidebarProject.svelte';
	import { shell } from './shell.svelte';

	const at = $derived(here());
	const project = $derived((page.params as Record<string, string | undefined>).project ?? page.url.searchParams.get('project') ?? '');
	const inProject = $derived(at.startsWith('/projects/'));
	const projects = $derived(shell.projects?.data?.projects ?? []);
	const active = $derived(projects.filter((p) => !p.inactive));
	const inactive = $derived(projects.filter((p) => p.inactive));
	const on = (p: string) => !inProject && (at === p || at.startsWith(p + '/') || (p === '/inbox' && at.startsWith('/messages/')));
</script>

{#snippet item(p: string, icon: IconName, label: string, note = '')}
	<a href={to(p)} class="item" aria-current={on(p) ? 'page' : undefined}>
		<Icon name={icon} size={device.mac ? 16 : 19} weight={1.7} /><span class="grow">{label}</span>
		{#if note}<span class="note nums">{note}</span>{/if}
	</a>
{/snippet}

{#if shell.narrow && shell.sidebar}
	<button type="button" class="scrim" aria-label="Hide sidebar" onclick={() => (shell.sidebar = false)}></button>
{/if}
<nav class={['side', { over: shell.narrow, shown: shell.sidebar }]} aria-label="Main" inert={shell.narrow && !shell.sidebar}>
	<a class="brand" href={to('/')} aria-current={at === '/' ? 'page' : undefined}>Grok Work</a>
	<div class="list">
		{@render item('/search', 'search', 'Search', device.mac ? '⌘K' : '')}
		{@render item('/today', 'today', 'Today')}
		{@render item('/inbox', 'inbox', 'Inbox', shell.unread ? String(shell.unread) : '')}
		<h2>All projects</h2>
		{@render item('/running', 'play', 'Running', shell.running ? String(shell.running) : '')}
		{@render item('/sessions', 'sessions', 'Sessions')}
		{@render item('/cases', 'cases', 'Cases')}
		{@render item('/ship', 'ship', 'Ship')}
		{@render item('/reviews', 'reviews', 'Reviews')}
		{@render item('/deploys', 'deploys', 'Deploys')}
		{@render item('/spend', 'spend', 'Spend')}
		{@render item('/weekly', 'history', 'Weekly summary')}
		{@render item('/worktrees', 'worktrees', 'Worktrees')}
		{#if me.isAdmin}{@render item('/audit', 'list', 'Audit log')}{/if}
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
			<Icon name="account" size={18} weight={1.7} /><span class="grow trunc">{me.who?.displayName || 'Account'}</span>
		</a>
		{#if me.isAdmin}
			<a class="item gear" href={to('/config')} aria-label="Config" title="Config" aria-current={on('/config') ? 'page' : undefined}><Icon name="config" size={17} weight={1.7} /></a>
		{/if}
	</div>
</nav>

<style>
	.side {
		flex: none;
		display: flex;
		flex-direction: column;
		width: 232px;
		margin: calc(10px + var(--safe-t)) 0 calc(10px + var(--safe-b)) 10px;
		border-radius: 26px;
		background: var(--glass);
		-webkit-backdrop-filter: blur(24px) saturate(1.6);
		backdrop-filter: blur(24px) saturate(1.6);
		box-shadow: var(--shadow);
		z-index: 8;
	}
	.brand {
		flex: none;
		padding: 18px 20px 8px;
		font-size: 17px;
		font-weight: 700;
		text-decoration: none;
	}
	.list {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		padding: 0 10px 8px;
	}
	h2 {
		padding: 14px 10px 5px;
		font-size: 12px;
		line-height: 15px;
		font-weight: 600;
		color: var(--sec);
	}
	.side :global(.item) {
		display: flex;
		align-items: center;
		gap: 9px;
		width: 100%;
		min-height: 38px;
		padding: 0 10px;
		border: 0;
		border-radius: 12px;
		background: none;
		text-align: left;
		text-decoration: none;
	}
	.side :global(.item[aria-current='page']) {
		background: var(--sel);
		font-weight: 600;
	}
	.side :global(.note) {
		font-size: 12px;
		font-weight: 400;
		color: var(--sec);
	}
	.foot {
		flex: none;
		display: flex;
		gap: 2px;
		padding: 6px 10px 10px;
		border-top: 0.5px solid var(--line);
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
		width: 216px;
		margin: 0;
		border-radius: 0;
		border-right: 0.5px solid var(--line);
		background: var(--sidebar);
		-webkit-backdrop-filter: none;
		backdrop-filter: none;
		box-shadow: none;
	}
	:global([data-ui='mac']) .brand {
		padding: 17px 18px;
		font-size: 13px;
		line-height: 18px;
	}
	:global([data-ui='mac']) h2 {
		padding: 12px 8px 4px;
		font-size: 11px;
		line-height: 14px;
	}
	:global([data-ui='mac']) .side :global(.item) {
		min-height: 26px;
		gap: 7px;
		padding: 0 8px;
		border-radius: 6px;
	}
	:global([data-ui='mac']) .side :global(.note) {
		font-size: 11px;
	}
	:global([data-ui='mac']) .foot {
		padding: 6px 10px;
	}
</style>
