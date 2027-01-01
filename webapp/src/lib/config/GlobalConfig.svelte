<script lang="ts">
	import { post } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, exact, plural } from '#lib/format.ts';
	import { open, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import { Btn, Empty, KV, Row, Section, State, Status, Toggle } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import GitHubApp from './GitHubApp.svelte';
	import ItemSheet from './ItemSheet.svelte';
	import NewProject from './NewProject.svelte';
	import Remove from './Remove.svelte';
	import ModelAdd from './ModelAdd.svelte';
	import { GLOBAL, type Conf } from './schema';
	import SettingsFrame from './SettingsFrame.svelte';

	interface Rate {
		Model: string;
		Agent: string;
		Input: string;
		Output: string;
		CacheRead: string;
		CacheWrite: string;
	}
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
	const conf = new Resource<Conf>(() => '/config', { live: ['config'] });
	const tokens = new Resource<{ apiEnabled?: boolean; tokens?: Token[] }>(() => (conf.data?.webAuthEnabled ? '/config/api-tokens' : null));
	const skills = new Resource<{ skills?: { name: string; description?: string; source?: string }[] }>(() => '/config/skills');
	const reload = () => conf.reload();

	const rates = (c: Conf) => (c.modelRateItems as Rate[] | null) ?? [];
	const projects = (c: Conf) => (c.projects as { name: string; path?: string; disabled?: boolean; memberIds?: string[] }[] | null) ?? [];
	const channels = (c: Conf) => (c.channels as { channelId: string; project: string }[] | null) ?? [];
	const off = (c: Conf) => (c.disabledModels as string[] | null) ?? [];
	const names = $derived((conf.data?.modelOptions as { value: string; label: string; agent: string; priced?: boolean }[] | undefined) ?? []);
	// All of them, or a program whose models are all removed could not get a new one.
	const agents = ['Grok', 'Claude', 'Gemini'];
	const removed = (them = false) => `People can’t choose ${them ? 'them' : 'it'} for new sessions. You can add ${them ? 'them' : 'it'} again later. The next time model prices are saved, the price goes too, and past work on a model without a price doesn’t count in spend. To keep the price, leave ${them ? 'them' : 'it'} turned off.`;
	// Disabled models can't be chosen, so they are not offered.
	const models = $derived(agents.map((agent) => ({ group: agent, options: names.filter((m) => m.agent === agent && !off(conf.data ?? {}).includes(m.value)) })));

	interface Quota {
		account: string;
		agent: string;
		projects: string[];
		windows: { name: string; usedPercent: number; resetsAt?: string }[];
		observedAt?: string;
		blocked: boolean;
		blockedUntil?: string;
		signedOut?: boolean;
		down?: boolean;
	}
	const LIMITS: Record<string, string> = { five_hour: '5 hours', seven_day: '7 days', weekly: 'Week', monthly: 'Month' };
	const quotas = (c: Conf) => (c.quotas as Quota[] | null) ?? [];
	const limits = (q: Quota) => [
		...(q.signedOut ? ['Run “agy login” on the server, as the user that runs Grok Work. After a sign-in over SSH, see “Gemini models” in the README.'] : []),
		...(q.windows.length ? q.windows.map((w) => `${LIMITS[w.name] ?? w.name}: ${w.usedPercent}% used${w.resetsAt ? `, resets ${exact(w.resetsAt)}` : ''}`) : ['Use not known yet']),
		// A full window says when it resets. A refusal without one has only this.
		...(q.blockedUntil && !q.windows.some((w) => w.resetsAt === q.blockedUntil) ? [`Refused until ${exact(q.blockedUntil)}`] : []),
		...(q.observedAt ? [`Read ${ago(q.observedAt)}`] : [])
	];

	const RATE = [
		['Input', 'inputPerMTok', 'Input'],
		['Output', 'outputPerMTok', 'Output'],
		['CacheRead', 'cacheReadPerMTok', 'Cache read'],
		['CacheWrite', 'cacheWritePerMTok', 'Cache write']
	] as const;
	let edits = $state<Record<string, string>>({});
	let busy = $state(false);
	const cell = (r: Rate, k: (typeof RATE)[number][0]) => edits[`${r.Model}|${k}`] ?? r[k];
	async function savePrices(c: Conf) {
		busy = true;
		const ok = await act(async () => {
			const out: Record<string, Record<string, number>> = {};
			for (const r of rates(c)) {
				const row: Record<string, number> = {};
				for (const [k, key, label] of RATE) {
					const v = cell(r, k).trim();
					if (!v) continue;
					if (!(Number(v) >= 0)) throw new Error(`${label} for ${r.Model} must be a number.`);
					row[key] = Number(v);
				}
				if (Object.keys(row).length) out[r.Model] = row;
			}
			await post('/config/model-rates', { rates: out });
			await reload();
		}, 'Prices saved.');
		if (ok) edits = {};
		busy = false;
	}
	let secret = $state('');
	// A new project has no members or channels, so the next thing is its settings.
	async function added(r: Conf) {
		await shell.projects?.reload();
		await open(`/projects/${encodeURIComponent(String(r.project))}/settings`);
	}
	const owners = (c: Conf) => [...new Set(((c.projects ?? []) as { githubRepos?: { owner?: string }[] }[]).flatMap((p) => p.githubRepos ?? []).map((r) => r.owner ?? '').filter(Boolean))];
	const inherits = (c: Conf) => Number(c.storageInheritCount ?? 0);
</script>

<SettingsFrame title="Config" base="/config" back="/more" panes={GLOBAL} of={conf} {models}>
	{#snippet extra(pane, c)}
		{#if pane === 'models'}
			<Section title="Plan limits" foot="Claude reports its limits as it runs. Grok is asked every 5 minutes while a model setting uses it, and Gemini while its CLI is installed and one of its models is on. Gemini has no limits to show when it is paid by use.">
				{#each quotas(c) as q (q.account)}
					<Row title={q.projects.length ? `${q.agent} account of ${q.projects.join(', ')}` : q.agent}>
						{#each limits(q) as line (line)}<span class="limit">{line}</span>{/each}
						{#snippet end()}{#if q.signedOut}<Status text="not signed in" as="bad" />{:else if q.blocked}<Status text="limit reached" as="bad" />{:else if q.down}<Status text="not reachable" as="bad" />{/if}{/snippet}
					</Row>
				{/each}
			</Section>
			{#each agents as agent (agent)}
				{const mine = $derived(names.filter((m) => m.agent === agent))}
				{const offHere = $derived(mine.filter((m) => off(c).includes(m.value)).map((m) => m.value))}
				<Section title="{agent} models" foot="People can choose the models that are on. A model setting above that names one that is off counts as not set. Sessions keep a model that is removed." padded>
					{#snippet actions()}<ModelAdd {agent} saved={reload} />{/snippet}
					{#each mine as m (m.value)}
						<div class="model">
							<Toggle
								label={m.label}
								help={m.priced ? undefined : 'No price'}
								bind:checked={
									() => !off(c).includes(m.value),
									(on) => void act(async () => (await post('/config/models', { disabled: on ? off(c).filter((x) => x !== m.value) : [...off(c), m.value] }), reload())).then((ok) => void (ok || reload()))
								}
							/>
							<Remove what={m.label} action="model-remove" body={{ model: m.value }} message={removed()} saved={reload} />
						</div>
					{:else}<Empty title="No models" />{/each}
					{#if mine.length}
						<div class="hrow wrap">
							<Btn disabled={!offHere.length} onclick={async () => (await post('/config/models', { disabled: off(c).filter((x) => !offHere.includes(x)) }), reload())}>Turn all on</Btn>
							<Btn disabled={offHere.length === mine.length} onclick={async () => (await post('/config/models', { disabled: [...new Set([...off(c), ...mine.map((m) => m.value)])] }), reload())}>Turn all off</Btn>
							{#if offHere.length}
								<Btn
									danger
									confirm={{ title: `Remove ${plural(offHere.length, `${agent} model`)} that ${offHere.length === 1 ? 'is' : 'are'} off?`, message: removed(offHere.length > 1), ok: 'Remove', danger: true }}
									onclick={async () => {
										const r = await post<{ removed: string[]; kept: string[] }>('/config/model-remove', { models: offHere });
										await reload();
										if (r.kept.length) throw new Error(`${plural(r.removed.length, 'model')} removed. ${r.kept.join('. ')}.`);
									}}>Remove all that are off…</Btn
								>
							{/if}
						</div>
					{/if}
				</Section>
			{/each}
		{:else if pane === 'prices'}
			<Section title="Dollars per million tokens" foot="An empty price is unknown, not free. Turns on that model are left out of the total.">
				{#snippet actions()}
					<Btn
						confirm={{ title: 'Fetch published prices?', message: 'Replaces the prices of every model that the providers’ price pages list.', ok: 'Fetch prices' }}
						done="Prices updated."
						onclick={async () => {
							const r = await post<{ errors?: string[] }>('/config/model-rates/official');
							edits = {};
							await reload();
							if (r.errors?.length) throw new Error(`Some prices were not updated. ${r.errors.join('. ')}`);
						}}>Fetch published prices…</Btn
					>
				{/snippet}
				<div class="scroll">
					<table>
						<thead><tr><th scope="col">Model</th>{#each RATE as [k, , label] (k)}<th scope="col">{label}</th>{/each}</tr></thead>
						<tbody>
							{#each rates(c) as r (r.Model)}
								<tr>
									<th scope="row">{r.Model}</th>
									{#each RATE as [k, , label] (k)}
										<td><input inputmode="decimal" placeholder={device.phone ? label : undefined} aria-label="{label} for {r.Model}" bind:value={() => cell(r, k), (v) => (edits[`${r.Model}|${k}`] = v)} /></td>
									{/each}
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			</Section>
			{#if Object.keys(edits).length}
				<div class="hrow end"><Btn onclick={() => (edits = {})}>Undo changes</Btn><Btn primary {busy} onclick={() => savePrices(c)}>Save prices</Btn></div>
			{/if}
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
					{#if c.webAuthEnabled}
					<ItemSheet
						label="New token"
						title="New API token"
						ok="Create"
						action="api-tokens"
						asks={[{ key: 'label', label: 'What is it for?' }, { key: 'projects', label: 'Projects it can use', many: true, optional: true, options: projects(c).map((p) => ({ value: p.name, label: p.name })) }, { key: 'githubWrites', label: 'It can create issues and ship', toggle: true }]}
						saved={async (r) => {
							secret = String(r.secret ?? r.token ?? '');
							await tokens.reload();
						}}
					/>
					{/if}
				{/snippet}
				{#if !c.webAuthEnabled}<Row sub="Tokens need web sign-in, which is off on this server." />{:else if tokens.data && !tokens.data.apiEnabled}<Row sub="The API is off, so tokens don’t work yet. Set api.enabled in config.json." />{/if}
				{#if tokens.error}<Row sub={tokens.error} />{/if}
				{#if secret}
					<Row title={secret} mono sub="Copy it now. It is not shown again.">{#snippet end()}{#if navigator.clipboard}<Btn icon="copy" done="Token copied." onclick={() => navigator.clipboard.writeText(secret)}>Copy</Btn>{/if}{/snippet}</Row>
				{/if}
				{#each tokens.data?.tokens ?? [] as t (t.id)}
					<Row title={t.label || t.id} sub={[t.actorId, t.projects?.length ? t.projects.join(', ') : 'no projects', t.capabilities?.githubWrites && 'can write to GitHub', t.createdAt && `made ${ago(t.createdAt)}`, t.lastUsedAt ? `used ${ago(t.lastUsedAt)}` : ''].filter(Boolean).join(', ')}>
						{#snippet end()}
							{#if t.revokedAt}<Status text="revoked" as="neutral" />
							{:else}<Remove what="token {t.label || t.id}" action="api-tokens/revoke" body={{ id: t.id }} message="Scripts that use it stop working." saved={() => tokens.reload()} />{/if}
						{/snippet}
					</Row>
				{:else}{#if c.webAuthEnabled && !tokens.error}<Empty title="No tokens" />{/if}{/each}
			</Section>
		{:else if pane === 'ci'}
			<GitHubApp app={(c.githubApp ?? {}) as Record<string, never>} owners={owners(c)} {reload} />
		{:else if pane === 'storage'}
			{#if (c.storage as { configured?: boolean } | undefined)?.configured}
				<Section title="Now" foot="{plural(inherits(c), 'project')} {inherits(c) === 1 ? 'uses' : 'use'} it." padded>
					<div>
						<Btn
							danger
							confirm={{ title: 'Remove the global storage?', message: `${plural(inherits(c), 'project')} that ${inherits(c) === 1 ? 'uses' : 'use'} it will have no files page. The files themselves stay where they are.`, ok: 'Remove', danger: true }}
							done="Removed."
							onclick={async () => {
								await post('/config/storage', { backend: '', gcsBucket: '', prefix: '', driveFolderId: '', credentialsFile: '' });
								await reload();
							}}>Remove the global storage…</Btn
						>
					</div>
				</Section>
			{/if}
		{:else if pane === 'skills'}
			<State of={skills}>
				{#snippet children(d)}
					<Section title="Installed on the server">
						{#each d.skills ?? [] as s, i (i)}<Row title={s.name} sub={s.description && s.description.length > 2 ? s.description : ''} trail={s.source} />{:else}<Empty title="No skills" />{/each}
					</Section>
				{/snippet}
			</State>
		{:else if pane === 'projects'}
			<Section title="Projects">
				{#snippet actions()}
					<NewProject />
					<ItemSheet label="Add folder…" title="Add a folder on the server" action="project-add" asks={[{ key: 'name', label: 'Name' }, { key: 'path', label: 'Folder on the server', mono: true }]} saved={added} />
				{/snippet}
				{#each projects(c) as p (p.name)}
					<Row title={p.name} sub={[p.path, p.memberIds?.length ? plural(p.memberIds.length, 'member') : 'no members', plural(channels(c).filter((x) => x.project === p.name).length, 'channel'), p.disabled ? 'background work off' : ''].filter(Boolean).join(', ')} href={to(`/projects/${encodeURIComponent(p.name)}/settings`)}>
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

<style>
	.model {
		display: flex;
		align-items: center;
		gap: 10px;
	}
	.model :global(.toggle) {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.wrap {
		flex-wrap: wrap;
	}
	.limit {
		display: block;
		color: var(--sec);
		font-size: 13px;
	}
	:global([data-ui='mac']) .limit {
		font-size: 12px;
	}
	.scroll {
		overflow-x: auto;
	}
	table {
		width: 100%;
		border-collapse: collapse;
		font-size: 13px;
	}
	th {
		padding: 6px 10px;
		text-align: left;
		font-weight: 500;
	}
	thead th {
		color: var(--sec);
		font-size: 12px;
	}
	tbody tr {
		border-top: 0.5px solid var(--line);
	}
	td {
		padding: 4px;
	}
	input {
		width: 100%;
		min-width: 68px;
		min-height: 34px;
		padding: 4px 8px;
		border: 0;
		border-radius: 8px;
		background: var(--fill);
		font-size: 16px;
		text-align: right;
	}
	:global([data-ui='mac']) tbody th {
		white-space: nowrap;
	}
	:global([data-ui='phone']) {
		thead {
			display: none;
		}
		tbody tr {
			display: grid;
			grid-template-columns: repeat(4, 1fr);
			padding: 6px 10px 10px;
		}
		tbody th {
			grid-column: 1 / -1;
		}
		input {
			min-width: 0;
		}
		input::placeholder {
			font-size: 11px;
		}
	}
	.end {
		justify-content: flex-end;
	}
	:global([data-ui='mac']) input {
		min-height: 24px;
		min-width: 56px;
		border-radius: 5px;
		font-size: 12px;
	}
</style>
