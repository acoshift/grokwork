<script lang="ts">
	import { here, to } from '#lib/nav.ts';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	import { shell } from './shell.svelte';

	const at = $derived(here());
	const tabs: { p: string; icon: IconName; label: string }[] = [
		{ p: '/today', icon: 'today', label: 'Today' },
		{ p: '/', icon: 'projects', label: 'Projects' },
		{ p: '/inbox', icon: 'inbox', label: 'Inbox' },
		{ p: '/more', icon: 'more', label: 'More' }
	];
	const current = $derived(
		at === '/today' ? '/today' : at === '/inbox' || at.startsWith('/messages/') ? '/inbox' : at === '/search' ? '/search' : at === '/' || at.startsWith('/projects/') || at.startsWith('/prs/') ? '/' : '/more'
	);
</script>

<nav aria-label="Main">
	<div class="tabs glass">
		{#each tabs as t (t.p)}
			<a href={to(t.p)} aria-current={current === t.p ? 'page' : undefined}>
				<Icon name={t.icon} size={23} weight={1.7} />
				{t.label}
				{#if t.p === '/inbox' && shell.unread}<span class="badge">{shell.unread}<span class="sr"> unread</span></span>{/if}
			</a>
		{/each}
	</div>
	<a class="search glass" href={to('/search')} aria-label="Search" aria-current={current === '/search' ? 'page' : undefined}><Icon name="search" size={24} /></a>
</nav>

<style>
	nav {
		position: absolute;
		inset: auto 16px var(--dock);
		z-index: 5;
		display: flex;
		gap: 10px;
	}
	/* The page fades out behind the bar. */
	nav::before {
		content: '';
		position: absolute;
		inset: -14px -16px calc(-1 * var(--dock));
		z-index: -1;
		background: linear-gradient(transparent, var(--bg) 92%);
		pointer-events: none;
	}
	.tabs {
		flex: 1;
		display: flex;
		padding: 4px;
		border-radius: 32px;
	}
	.tabs a {
		position: relative;
		flex: 1;
		height: 54px;
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 2px;
		border-radius: 28px;
		font-size: 11px;
		line-height: 14px;
		font-weight: 500;
		text-decoration: none;
	}
	.search {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 62px;
		height: 62px;
		border-radius: 50%;
	}
	[aria-current='page'] {
		font-weight: 600;
	}
	.tabs [aria-current='page'] {
		background: var(--pick);
	}
	.badge {
		position: absolute;
		top: 4px;
		left: calc(50% + 5px);
		min-width: 17px;
		padding: 0 4px;
		border-radius: 9px;
		background: var(--stop);
		color: var(--inv);
		font-size: 11px;
		line-height: 17px;
		font-weight: 600;
		text-align: center;
	}
</style>
