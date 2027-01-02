<script lang="ts">
	import { post } from '#lib/api.ts';
	import { ago, plural } from '#lib/format.ts';
	import { open, param, setParam, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import { Act, Btn, Empty, KV, Menu, Row, Section, State, Status } from '#lib/ui/index.ts';
	import GitHubApp from './GitHubApp.svelte';
	import ItemSheet from './ItemSheet.svelte';
	import NewProject from './NewProject.svelte';
	import Remove from './Remove.svelte';
	import ModelGrid from './ModelGrid.svelte';
	import ModelsPane from './ModelsPane.svelte';
	import { AGENTS, modelName, modelsOf, offModels } from './models';
	import Prices from './Prices.svelte';
	import { GLOBAL, type Conf } from './schema';
	import SettingsFrame from './SettingsFrame.svelte';

	interface Token {
		id: string;
		label?: string;
		actorId?: string;
		projects?: string[];
		capabilities?: { githubWrites?: boolean };
		revokedAt?: string;
		createdAt?: string;
		lastUsedAt?: string;
	}
	interface Skill {
		name: string;
		description?: string;
		source?: string;
	}
	const conf = new Resource<Conf>(() => '/config', { live: ['config'] });
	const tokens = new Resource<{ apiEnabled?: boolean; tokens?: Token[] }>(() => (conf.data?.webAuthEnabled ? '/config/api-tokens' : null));
	const skills = new Resource<{ skills?: Skill[] }>(() => '/config/skills');
	const reload = () => conf.reload();

	const projects = (c: Conf) => (c.projects as { name: string; path?: string; disabled?: boolean; memberIds?: string[] }[] | null) ?? [];
	const channels = (c: Conf) => (c.channels as { channelId: string; project: string }[] | null) ?? [];
	// Disabled models can't be chosen, so they are not offered.
	const models = $derived.by(() => {
		const c = conf.data ?? {};
		return AGENTS.map((agent) => ({ group: agent, options: modelsOf(c).filter((m) => m.agent === agent && !offModels(c).includes(m.value)).map((m) => ({ value: m.value, label: modelName(m.value) })) }));
	});
	const bySource = (all: Skill[]) => {
		const out = new Map<string, Skill[]>();
		for (const s of all) out.set(s.source ?? '', [...(out.get(s.source ?? '') ?? []), s]);
		return [...out];
	};
	function sourceName(s: string) {
		const [kind, name] = s.split(':');
		const user = /^user \((.+)\)$/.exec(s);
		if (kind === 'project') return `From ${name}`;
		if (kind === 'plugin') return `From the plugin ${name}`;
		if (user) return `From ${user[1].charAt(0).toUpperCase() + user[1].slice(1)} on this server`;
		return s.startsWith('bundled') ? 'Come with Grok' : s || 'Other';
	}
	const sums = $derived(skills.data ? { skills: `${skills.data.skills?.length ?? 0} found` } : undefined);

	let secret = $state('');
	let adding = $state(false);
	let removing = $state(false);
	const programOf = (at: string) => AGENTS.find((a) => a.toLowerCase() === at);

	// A new project has no members or channels, so the next thing is its settings.
	async function added(r: Conf) {
		await shell.projects?.reload();
		await open(`/projects/${encodeURIComponent(String(r.project))}/settings`);
	}
	async function fetchPrices() {
		const r = await post<{ errors?: string[] }>('/config/model-rates/official');
		await reload();
		if (r.errors?.length) throw new Error(`Some prices were not updated. ${r.errors.join('. ')}`);
	}
	const owners = (c: Conf) => [...new Set(((c.projects ?? []) as { githubRepos?: { owner?: string }[] }[]).flatMap((p) => p.githubRepos ?? []).map((r) => r.owner ?? '').filter(Boolean))];
	const inherits = (c: Conf) => Number(c.storageInheritCount ?? 0);
	const settings = (name: string) => to(`/projects/${encodeURIComponent(name)}/settings`);
</script>

<SettingsFrame title="Settings" subtitle="For all projects" base="/config" back="/more" panes={GLOBAL} of={conf} {models} {sums}>
	{#snippet actions(pane, c, at)}
		{#if pane === 'models' && programOf(at)}
			<Act icon="trash" label="Remove models" onclick={() => (removing = true)} />
			<Act icon="plus" label="Add a model" onclick={() => (adding = true)} />
		{:else if pane === 'prices'}
			<Menu
				icon="filter"
				label="Prices"
				items={[
					{ label: 'All models', checked: !param('without'), onclick: () => setParam('without', undefined) },
					{ label: 'Only those without a price', checked: !!param('without'), onclick: () => setParam('without', '1') },
					{ label: 'Fetch published prices…', gap: true, confirm: { title: 'Fetch published prices?', message: 'Replaces the prices of every model that the providers’ price pages list.', ok: 'Fetch prices' }, done: 'Prices updated.', onclick: fetchPrices }
				]}
			/>
		{/if}
	{/snippet}
	{#snippet below(c)}
		<Section title="Projects" count={projects(c).length}>
			{#snippet actions()}<Btn href={to('/config', { pane: 'projects' })}>Add or remove</Btn>{/snippet}
			{#each projects(c) as p (p.name)}<Row title={p.name} sub={p.memberIds?.length ? plural(p.memberIds.length, 'person', 'people') : 'Nobody but admins'} href={settings(p.name)} />{/each}
		</Section>
	{/snippet}
	{#snippet extra(pane, c, at)}
		{#if pane === 'models'}
			{const agent = $derived(programOf(at))}
			{#if agent}
				<ModelGrid {agent} conf={c} {reload} bare bind:adding bind:removing />
				<p class="sec small">The cost of a model without a price is missing from Spend. Sessions keep a model that is turned off or removed.</p>
			{:else if !at}<ModelsPane conf={c} {reload} />{/if}
		{:else if pane === 'prices'}
			<Prices conf={c} {reload} />
		{:else if pane === 'discord' && !c.discordEnabled}
			<Section title="Discord is off">
				<Row sub="There is no bot token. Everything else works without it." />
				<Row title="Turn it on" sub="Set discordToken in config.json, or DISCORD_BOT_TOKEN, and restart Grok Work.{channels(c).length ? ` The ${plural(channels(c).length, 'channel')} in the config ${channels(c).length === 1 ? 'does' : 'do'} nothing until then.` : ''}" />
				<Row title="What the bot does, and how to make one" href="https://github.com/acoshift/grokwork/blob/main/docs/discord.md" external />
			</Section>
		{:else if pane === 'discord'}
			<Section title="Channels">
				{#snippet actions()}
					<ItemSheet label="Add channel" title="Add a channel" action="channel-add" asks={[{ key: 'channelId', label: 'Channel ID', mono: true }, { key: 'project', label: 'Project', options: projects(c).map((p) => ({ value: p.name, label: p.name })), value: projects(c)[0]?.name }]} saved={reload} />
				{/snippet}
				{#each channels(c) as ch (ch.channelId)}
					<Row title={ch.channelId} mono sub={ch.project}>{#snippet end()}<Remove what="channel {ch.channelId}" action="channel-remove" body={{ channelId: ch.channelId }} saved={reload} />{/snippet}</Row>
				{:else}<Empty title="No channels" />{/each}
			</Section>
			<Section title="Bot" foot="Opening the link again for a server the bot is already in updates its permissions. It also needs Message Content Intent, in Discord’s developer portal.">
				{#if typeof c.inviteURL === 'string' && c.inviteURL.startsWith('https://discord.com/')}
					{const link = $derived(c.inviteURL)}
					<Row title="Add the bot to a server" sub="View channels, send and manage messages, pin messages, attach files, read history, create and write in threads" href={link} external>
						{#snippet end()}{#if navigator.clipboard}<Btn plain icon="copy" label="Copy the link" done="Link copied." onclick={() => navigator.clipboard.writeText(link)} />{/if}{/snippet}
					</Row>
					<KV label="Client ID" value={String(c.clientId ?? '')} mono />
					<KV label="Permissions" value={String(c.invitePermissions ?? '')} mono />
				{:else}<Row sub="No link: {c.inviteError || 'the bot’s ID is not known'}. Set discordToken or discordClientId in config.json." />{/if}
			</Section>
		{:else if pane === 'access'}
			<Section title="API tokens" foot="For scripts and remote agents. Add a token’s account ID to a team that has a role in each project it uses: a direct member gets nothing from it.">
				{#snippet actions()}
					{#if c.webAuthEnabled}<ItemSheet
						label="New token"
						title="New API token"
						ok="Create"
						action="api-tokens"
						asks={[{ key: 'label', label: 'What is it for?' }, { key: 'projects', label: 'Projects it can use', many: true, optional: true, options: projects(c).map((p) => ({ value: p.name, label: p.name })) }, { key: 'githubWrites', label: 'It can create issues and ship', toggle: true }]}
						saved={async (r) => {
							secret = String(r.secret ?? r.token ?? '');
							await tokens.reload();
						}}
					/>{/if}
				{/snippet}
				{#if !c.webAuthEnabled}<Row sub="Tokens need web sign-in, which is off on this server." />{:else if tokens.data && !tokens.data.apiEnabled}<Row sub="The API is off, so tokens don’t work yet. Set api.enabled in config.json." />{/if}
				{#if tokens.error}<Row sub={tokens.error} />{/if}
				{#if secret}
					<Row title={secret} mono sub="Copy it now. It is not shown again.">{#snippet end()}{#if navigator.clipboard}<Btn icon="copy" done="Token copied." onclick={() => navigator.clipboard.writeText(secret)}>Copy</Btn>{/if}{/snippet}</Row>
				{/if}
				{#each tokens.data?.tokens ?? [] as t (t.id)}
					<Row title={t.label || t.id} sub={[t.actorId, t.projects?.length ? t.projects.join(', ') : 'no projects', t.capabilities?.githubWrites && 'can write to GitHub', t.createdAt && `made ${ago(t.createdAt, true)}`, t.lastUsedAt ? `used ${ago(t.lastUsedAt, true)}` : ''].filter(Boolean).join(', ')}>
						{#snippet end()}
							{#if t.revokedAt}<Status text="Revoked" as="neutral" />
							{:else}<Remove what="token {t.label || t.id}" action="api-tokens/revoke" body={{ id: t.id }} message="Scripts that use it stop working." saved={() => tokens.reload()} />{/if}
						{/snippet}
					</Row>
				{:else}{#if c.webAuthEnabled && !tokens.error}<Empty title="No tokens" />{/if}{/each}
			</Section>
		{:else if pane === 'deploys'}
			{#if c.maxConcurrentDeploys}<Section title="At once"><KV label="Deploys at once" value={String(c.maxConcurrentDeploys)} /><Row sub="Others wait for their turn. Change it with maxConcurrentDeploys in config.json." /></Section>{/if}
		{:else if pane === 'ci'}
			<GitHubApp app={(c.githubApp ?? {}) as Record<string, never>} owners={owners(c)} {reload} />
		{:else if pane === 'storage'}
			{#if (c.storage as { configured?: boolean } | undefined)?.configured}
				<Section title="Now" foot="{plural(inherits(c), 'project')} {inherits(c) === 1 ? 'uses' : 'use'} it." padded>
					<div>
						<Btn
							danger
							confirm={{ title: 'Remove the storage of all projects?', message: `${plural(inherits(c), 'project')} that ${inherits(c) === 1 ? 'uses' : 'use'} it will have no files page. The files themselves stay where they are.`, ok: 'Remove', danger: true }}
							done="Removed."
							onclick={async () => {
								await post('/config/storage', { backend: '', gcsBucket: '', prefix: '', driveFolderId: '', credentialsFile: '' });
								await reload();
							}}>Remove this storage…</Btn
						>
					</div>
				</Section>
			{/if}
		{:else if pane === 'skills'}
			<State of={skills}>
				{#snippet children(d)}
					{#each bySource(d.skills ?? []) as [source, all] (source)}
						<Section title={sourceName(source)}>
							{#each all as s, i (i)}<Row title={s.name} sub={s.description && s.description.length > 2 ? s.description : ''} />{/each}
						</Section>
					{:else}<Empty title="No skills" text="Put them in the skills folder of Grok or Claude on the server, or in a project." />{/each}
				{/snippet}
			</State>
		{:else if pane === 'projects'}
			<Section title="Projects">
				{#snippet actions()}
					<ItemSheet label="Add folder…" title="Add a folder on the server" action="project-add" asks={[{ key: 'name', label: 'Name' }, { key: 'path', label: 'Folder on the server', mono: true }]} saved={added} />
					<NewProject />
				{/snippet}
				{#each projects(c) as p (p.name)}
					<Row title={p.name} sub={[p.path, p.memberIds?.length ? plural(p.memberIds.length, 'member') : 'no members', c.discordEnabled ? plural(channels(c).filter((x) => x.project === p.name).length, 'channel') : '', p.disabled ? 'background work off' : ''].filter(Boolean).join(', ')} href={to(`/projects/${encodeURIComponent(p.name)}/settings`)}>
						{#snippet end()}
							<Remove
								what="project {p.name}"
								action="project-remove"
								body={{ name: p.name }}
								message="Its settings, members, channels, and stored keys are removed from Grok Work. The folder on the server, sessions, and history stay."
								saved={async () => {
									await reload();
									await shell.projects?.reload();
								}}
							/>
						{/snippet}
					</Row>
				{/each}
			</Section>
		{/if}
	{/snippet}
</SettingsFrame>
