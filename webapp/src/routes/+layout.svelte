<script lang="ts">
	import '../app.css';
	import { afterNavigate, goto, onNavigate } from '$app/navigation';
	import { updated } from '$app/state';
	import { untrack } from 'svelte';
	import { device } from '#lib/device.svelte.ts';
	import { post } from '#lib/api.ts';
	import { connect } from '#lib/live.ts';
	import { me } from '#lib/me.svelte.ts';
	import { leaveByLink, open, param, setParam, to } from '#lib/nav.ts';
	import { push } from '#lib/push.svelte.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ConversationList, InboxList, NavCounts, ProjectList } from '#lib/types.ts';
	import { Btn, Spinner } from '#lib/ui/index.ts';
	import Overlays from '#lib/ui/Overlays.svelte';
	import QuickView from '#lib/ui/QuickView.svelte';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import Sidebar from '#lib/ui/Sidebar.svelte';
	import TabBar from '#lib/ui/TabBar.svelte';
	import { page } from '$app/state';

	let { children } = $props();

	void me.load();
	const ready = $derived(!!me.who);
	shell.projects = new Resource<ProjectList>(() => (ready ? '/projects' : null), { live: ['dashboard', 'ship', 'history', 'config'] });
	shell.repos = new Resource(() => (ready ? '/repos' : null), { live: ['config'] });
	// A new picture is a change of config, so nobody has to ask for it.
	shell.people = new Resource(() => (ready ? '/people' : null), { live: ['config'] });
	shell.inbox = new Resource<InboxList>(() => (ready ? '/inbox' : null), { live: ['inbox'] });
	shell.messages = new Resource<ConversationList>(() => (ready && me.who?.authEnabled ? '/messages' : null), { live: ['messages', 'config'] });
	// A phone shows these on its More page only. A team review that is asked for comes with a notice.
	shell.counts = new Resource<NavCounts>(() => (ready && (!device.phone || page.url.pathname === to('/more')) ? '/counts' : null), { live: ['cases', 'inbox', 'config'] });
	$effect(() => {
		if (ready) connect();
	});

	$effect(() => {
		if (me.who?.authEnabled) untrack(() => void push.start());
	});
	// A notification leads here with the number of its notice, which reads it.
	const notice = $derived(ready ? Number(param('notice')) : 0);
	$effect(() => {
		if (!notice) return;
		const seq = notice;
		void post('/inbox/read', { seq }).then(() => shell.inbox?.reload()).catch(() => {});
		void setParam('notice', undefined);
	});
	$effect(() => {
		// Until both lists are here the number would be wrong.
		if (push.id && shell.inbox?.data && shell.messages?.data) void navigator.setAppBadge?.(shell.unread).catch(() => {});
	});
	// A tap on a notification while the app is open (static/sw.js).
	$effect(() => {
		const sw = navigator.serviceWorker;
		const go = (ev: MessageEvent) => {
			const path = ev.data?.type === 'open' ? String(ev.data.path) : '';
			if (!/^\/(?!\/)/.test(path)) return;
			ev.ports[0]?.postMessage('ok');
			void goto(path);
		};
		sw?.addEventListener('message', go);
		return () => sw?.removeEventListener('message', go);
	});

	let width = $state(innerWidth);
	$effect(() => {
		shell.narrow = !device.phone && width < (device.pad ? 1000 : 860);
	});

	// A chat's message box takes the place of the tab bar.
	const chat = $derived(['/sessions/[id]', '/projects/[project]/sessions/[id]', '/projects/[project]/agent', '/prs/[owner]/[repo]/[n]/ask', '/messages/[id]'].includes(page.route.id ?? ''));

	onNavigate((nav) => {
		// After a deploy the running page's code is gone from the server. Moving on
		// is the moment to pick up the new one.
		if (updated.current && nav.to && !nav.shallow) {
			if (nav.from && nav.type !== 'popstate') shell.went(nav.from.url, nav.to.url);
			sessionStorage.setItem('moved', '1');
			location.href = nav.to.url.href;
		}
	});
	afterNavigate((nav) => {
		shell.sidebar = false;
		if (!nav.to) return;
		if (nav.type === 'enter') {
			// A reload, or the one above, stays where it was. An address that somebody
			// opens has no page before it.
			const how = (performance.getEntriesByType('navigation')[0] as PerformanceNavigationTiming | undefined)?.type;
			if (how !== 'navigate' || sessionStorage.getItem('moved')) shell.arrived(nav.to.url);
			sessionStorage.removeItem('moved');
		} else if (nav.type === 'popstate') shell.arrived(nav.to.url);
		else if (nav.from) shell.went(nav.from.url, nav.to.url);
	});

	function key(ev: KeyboardEvent) {
		if ((ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === 'k') {
			ev.preventDefault();
			void open('/search');
		} else if (ev.key === 'Escape' && shell.sidebar) shell.sidebar = false;
	}
</script>

<svelte:window bind:innerWidth={width} onkeydown={key} onclick={leaveByLink} />

{#if me.who}
	<div class="shell">
		{#if !device.phone}<Sidebar />{/if}
		<main>{@render children()}</main>
		{#if device.phone && !chat && !shell.docked}<TabBar />{/if}
	</div>
{:else}
	<div class="wait">
		{#if me.error}
			<p>{me.error}</p>
			<Btn onclick={me.load}>Try again</Btn>
		{:else}<Spinner size={26} />{/if}
	</div>
{/if}
<QuickView />
<Overlays />

<style>
	.shell {
		position: relative;
		display: flex;
		height: 100dvh;
		overflow: hidden;
	}
	main {
		flex: 1;
		min-width: 0;
		height: 100%;
	}
	.wait {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 14px;
		height: 100dvh;
		padding: 24px;
		text-align: center;
	}
</style>
