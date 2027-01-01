<script lang="ts">
	import { here, to } from '#lib/nav.ts';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	import { shell } from './shell.svelte';

	const at = $derived(here());
	const tabs: { p: string; icon: IconName; label: string }[] = [
		{ p: '/', icon: 'projects', label: 'Projects' },
		{ p: '/today', icon: 'today', label: 'Today' },
		{ p: '/inbox', icon: 'inbox', label: 'Inbox' },
		{ p: '/more', icon: 'more', label: 'More' }
	];
	const current = $derived(
		at === '/today' ? '/today' : at === '/inbox' || at.startsWith('/messages/') ? '/inbox' : at === '/search' ? '/search' : at === '/' || at.startsWith('/projects/') || at.startsWith('/prs/') ? '/' : '/more'
	);
</script>

<nav aria-label="Main">
	<div class="tabs">
		{#each tabs as t (t.p)}
			<a href={to(t.p)} aria-current={current === t.p ? 'page' : undefined}>
				<Icon name={t.icon} size={24} />
				{t.label}
				{#if t.p === '/inbox' && shell.unread}<span class="badge">{shell.unread}<span class="sr"> unread</span></span>{/if}
			</a>
		{/each}
	</div>
	<a class="search" href={to('/search')} aria-label="Search" aria-current={current === '/search' ? 'page' : undefined}><Icon name="search" size={24} /></a>
</nav>

<style>
	nav {
		position: absolute;
		inset: auto 16px var(--dock);
		z-index: 5;
		display: flex;
		gap: 10px;
	}
	.tabs,
	.search {
		background: var(--glass);
		-webkit-backdrop-filter: blur(20px) saturate(1.6);
		backdrop-filter: blur(20px) saturate(1.6);
		box-shadow: var(--shadow);
		border-radius: 99px;
	}
	.tabs {
		flex: 1;
		display: flex;
		padding: 4px;
	}
	.tabs a {
		position: relative;
		flex: 1;
		height: 52px;
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 1px;
		border-radius: 99px;
		font-size: 11px;
		line-height: 14px;
		font-weight: 500;
		text-decoration: none;
	}
	.search {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 60px;
	}
	[aria-current='page'] {
		font-weight: 600;
	}
	.tabs [aria-current='page'] {
		background: var(--fill);
	}
	.badge {
		position: absolute;
		top: 3px;
		left: calc(50% + 5px);
		min-width: 17px;
		padding: 0 4px;
		border-radius: 9px;
		background: var(--red);
		color: light-dark(#fff, #1c1c1c);
		font-size: 11px;
		line-height: 17px;
		font-weight: 600;
		text-align: center;
	}
</style>
