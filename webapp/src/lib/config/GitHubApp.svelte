<script lang="ts">
	import { post } from '#lib/api.ts';
	import { newTab } from '#lib/nav.ts';
	import { Btn, Field, FormSheet, Row, Section, Status } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import type { Conf } from './schema';

	interface App {
		appId?: string;
		name?: string;
		url?: string;
		keySet?: boolean;
		mode?: 'default' | 'own' | 'off';
		/** The app that sends this project's results now. */
		uses?: string;
		/** Why the gh login sent the last result instead. */
		problem?: string;
	}
	interface Place {
		project: string;
		owner: string;
		repo: string;
		ok: boolean;
		error?: string;
	}
	// The GitHub App that sends check results. Without a project it is that of all projects.
	let { app, project, owners, reload }: { app: App; project?: string; owners: string[]; reload: () => Promise<unknown> } = $props();

	const mode = $derived(project ? (app.mode ?? 'default') : 'own');
	const set = $derived(mode === 'own' && !!app.keySet);
	let open = $state(false);
	let owner = $state('');
	let appId = $state('');
	let key = $state('');
	let picked = $state('');
	let places = $state<Place[]>();

	const form = $derived.by(() => {
		const at = owner.trim() ? `https://github.com/organizations/${encodeURIComponent(owner.trim())}/settings/apps/new` : 'https://github.com/settings/apps/new';
		// GitHub allows 34 characters, and no two apps with one name.
		const q = new URLSearchParams({ name: `Grok Work ${owner.trim()}`.trim().slice(0, 34), url: 'https://github.com/acoshift/grokwork', public: 'false', statuses: 'write' });
		return `${at}?${q}`;
	});

	function show() {
		owner = owners[0] ?? '';
		appId = app.appId ?? '';
		key = picked = '';
		open = true;
	}
	async function pick(ev: Event & { currentTarget: HTMLInputElement }) {
		const file = ev.currentTarget.files?.[0];
		if (!file) return;
		if (file.size > 20_000) return void act(() => Promise.reject(new Error('That file is too large to be a private key.')));
		key = await file.text();
		picked = file.name;
	}
	async function save() {
		await post(project ? '/config/project-github-app' : '/config/github-app', { ...(project ? { project, mode: 'own' } : {}), appId: appId.trim(), privateKey: key });
		key = picked = '';
		places = undefined;
		await reload();
	}
	const use = (m: string) => async () => {
		await post('/config/project-github-app', { project, mode: m });
		places = undefined;
		await reload();
	};
	async function check() {
		places = (await post<{ repos: Place[] }>('/config/github-app-check', project ? { project } : {})).repos;
		await reload();
	}
	const install = $derived(app.url?.startsWith('https://github.com/') ? `${app.url}/installations/new` : undefined);
	const foot = $derived(
		project
			? 'GitHub shows the name and logo of the app that sends a result. A project needs its own app only for another logo, or when its repository belongs to another GitHub account.'
			: 'GitHub shows the name and logo of the app that sends a result. Without one, results come from the server’s gh login. Projects can use an app of their own.'
	);
</script>

<Section title={project ? 'GitHub App for results' : 'GitHub App'} {foot}>
	{#snippet actions()}
		{#if set}<Btn onclick={show}>Change…</Btn>{:else if !project}<Btn onclick={show}>Set up…</Btn>{/if}
		{#if set || app.uses}<Btn onclick={check}>Check</Btn>{/if}
	{/snippet}
	{#if project}
		<Row title={mode === 'own' ? app.name || 'Its own app' : mode === 'off' ? 'No app' : app.uses || 'No app is set up'} sub={mode === 'own' ? `This project’s own app, ID ${app.appId}` : mode === 'off' ? 'Results come from the server’s gh login.' : app.uses ? 'The app of all projects' : 'Results come from the server’s gh login. Set one up in Config, under CI and safety.'} />
	{:else if set}
		<Row title={app.name} sub="App ID {app.appId}" href={app.url} external />
	{:else}<Row sub="Not set up. Results come from the server’s gh login." />{/if}
	{#if app.problem}<Row title="The last result came from the gh login" sub={app.problem}>{#snippet meta()}<Status text="problem" as="bad" />{/snippet}</Row>{/if}
	{#if set && install}<Row title="Install it on GitHub" sub="Choose the repositories whose results it sends." href={install} external />{/if}
	{#each places ?? [] as p (p.project + p.owner + p.repo)}
		<Row title="{p.owner}/{p.repo}" sub={p.error}>{#snippet meta()}<Status text={p.ok ? 'installed' : 'not ready'} as={p.ok ? 'good' : 'bad'} />{/snippet}</Row>
	{/each}
	{#if places && !places.length}<Row sub={project ? 'This project has no repository on GitHub.' : 'No project reports its results to GitHub yet. Turn that on in a project’s settings, under Checks.'} />{/if}
	<div class="hrow pad">
		{#if project}
			{#if mode !== 'own'}<Btn onclick={show}>Use its own app…</Btn>{/if}
			{#if mode !== 'default'}<Btn confirm={mode === 'own' ? { title: 'Use the app of all projects?', message: 'The key of this project’s own app is removed from Grok Work.', ok: 'Use it' } : undefined} onclick={use('default')}>Use the app of all projects</Btn>{/if}
			{#if mode !== 'off'}<Btn confirm={mode === 'own' ? { title: 'Use no app?', message: 'The key of this project’s own app is removed from Grok Work.', ok: 'Use no app' } : undefined} onclick={use('off')}>Use no app</Btn>{/if}
		{:else if set}
			<Btn
				danger
				confirm={{ title: 'Remove the app?', message: 'Its key is removed from Grok Work, and results come from the gh login again. The app stays on GitHub.', ok: 'Remove', danger: true }}
				onclick={async () => {
					await post('/config/github-app', { clear: true });
					places = undefined;
					await reload();
				}}>Remove…</Btn
			>
		{/if}
	</div>
</Section>

<FormSheet title={project ? `An app for ${project}` : 'Set up the GitHub App'} ok="Save" disabled={!appId.trim() || (!key.trim() && !app.keySet)} bind:open submit={save}>
	<p><strong>1.</strong> Create the app on GitHub. The form is filled in: choose a name that nobody uses, and create it.</p>
	<Field label="GitHub organization" bind:value={owner} help="The one that owns the repositories. Leave it empty for your own account." />
	<p><a href={form} {...newTab(form)}>Open the form on GitHub</a></p>
	<p><strong>2.</strong> On the app’s page, copy the App ID, upload a logo, and generate a private key. <a href="/static/icon-512.png" download="grok-work.png">Download the Grok Work logo</a></p>
	<Field label="App ID" mono bind:value={appId} />
	<label class="file">
		<span>Private key file</span>
		<input type="file" onchange={pick} />
	</label>
	<Field label="Or paste the key" type="password" mono bind:value={key} help={picked ? `From ${picked}.` : app.keySet ? 'Empty keeps the stored key.' : 'The whole text of the .pem file.'} />
	<p class="sec small"><strong>3.</strong> After you save, install the app on the repositories. The key is never shown again.</p>
</FormSheet>

<style>
	.pad {
		padding: 8px 16px 14px;
	}
	.pad:empty {
		display: none;
	}
	:global([data-ui='mac']) .pad {
		padding: 8px 0 0;
	}
	.file {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.file input {
		max-width: 100%;
		color: var(--sec);
	}
	.file input::file-selector-button {
		margin-right: 10px;
		padding: 7px 14px;
		border: 0;
		border-radius: 999px;
		background: var(--fill);
		color: var(--ink);
		font: inherit;
	}
</style>
