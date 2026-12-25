<script lang="ts">
	import { post } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import { Btn, Empty, Row, Section, State, Toggle } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import ItemSheet from './ItemSheet.svelte';
	import Remove from './Remove.svelte';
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
		prefix?: string;
		createdAt?: string;
		lastUsedAt?: string;
	}
	const conf = new Resource<Conf>(() => '/config', { live: ['config'] });
	const tokens = new Resource<{ apiEnabled?: boolean; tokens?: Token[] }>(() => '/config/api-tokens');
	const skills = new Resource<{ skills?: { name: string; description?: string; source?: string }[] }>(() => '/config/skills');
	const reload = () => conf.reload();

	const rates = (c: Conf) => (c.modelRateItems as Rate[] | null) ?? [];
	const projects = (c: Conf) => (c.projects as { name: string; disabled?: boolean }[] | null) ?? [];
	const channels = (c: Conf) => (c.channels as { channelId: string; project: string }[] | null) ?? [];
	const off = (c: Conf) => (c.disabledModels as string[] | null) ?? [];
	const names = $derived((conf.data?.modelOptions as { value: string; label: string; agent: string }[] | undefined) ?? []);
	const agents = $derived([...new Set(names.map((m) => m.agent))]);
	// Disabled models can't be chosen, so they are not offered.
	const models = $derived(agents.map((agent) => ({ group: agent, options: names.filter((m) => m.agent === agent && !off(conf.data ?? {}).includes(m.value)) })));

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
</script>

<SettingsFrame title="Config" base="/config" back="/more" panes={GLOBAL} of={conf} {models}>
	{#snippet extra(pane, c)}
		{#if pane === 'models'}
			{#each agents as agent (agent)}
			<Section title="{agent} models people can use" padded>
				{#each names.filter((m) => m.agent === agent) as m (m.value)}
					<Toggle
						label={m.label}
						bind:checked={
							() => !off(c).includes(m.value),
							(on) => void act(async () => (await post('/config/models', { disabled: on ? off(c).filter((x) => x !== m.value) : [...off(c), m.value] }), reload())).then((ok) => void (ok || reload()))
						}
					/>
				{/each}
			</Section>
			{/each}
		{:else if pane === 'prices'}
			<Section title="Dollars per million tokens" foot="An empty price is unknown, not free. Turns on that model are left out of the total.">
				{#snippet actions()}
					<Btn
						confirm={{ title: 'Fetch published prices?', message: 'Replaces the prices of every model that the providers’ price pages list.', ok: 'Fetch prices' }}
						done="Prices updated."
						onclick={async () => {
							await post('/config/model-rates/official');
							edits = {};
							await reload();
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
			{#if typeof c.inviteURL === 'string' && c.inviteURL.startsWith('https://discord.com/')}<Section><Row title="Add the bot to a server" href={c.inviteURL} external /></Section>{/if}
		{:else if pane === 'access'}
			<Section title="API tokens" foot="For scripts that use the operator API.">
				{#snippet actions()}
					<ItemSheet
						label="New token"
						title="New API token"
						ok="Create"
						action="api-tokens"
						asks={[{ key: 'label', label: 'What is it for?' }]}
						saved={async (r) => {
							secret = String(r.secret ?? r.token ?? '');
							await tokens.reload();
						}}
					/>
				{/snippet}
				{#if secret}
					<Row title={secret} mono sub="Copy it now. It is not shown again.">{#snippet end()}{#if navigator.clipboard}<Btn icon="copy" done="Token copied." onclick={() => navigator.clipboard.writeText(secret)}>Copy</Btn>{/if}{/snippet}</Row>
				{/if}
				{#each tokens.data?.tokens ?? [] as t (t.id)}
					<Row title={t.label || t.id} sub={[t.prefix, t.createdAt && `made ${ago(t.createdAt)}`, t.lastUsedAt ? `used ${ago(t.lastUsedAt)}` : ''].filter(Boolean).join(', ')}>
						{#snippet end()}<Remove what="token {t.label || t.id}" action="api-tokens/revoke" body={{ id: t.id }} message="Scripts that use it stop working." saved={() => tokens.reload()} />{/snippet}
					</Row>
				{:else}<Empty title="No tokens" />{/each}
			</Section>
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
					<ItemSheet
						label="Add project"
						title="Add a project"
						action="project-add"
						asks={[{ key: 'name', label: 'Name' }, { key: 'path', label: 'Folder on the server', mono: true }]}
						saved={async () => {
							await reload();
							await shell.projects?.reload();
						}}
					/>
				{/snippet}
				{#each projects(c) as p (p.name)}
					<Row title={p.name} sub={p.disabled ? 'Disabled' : ''} href={to(`/projects/${encodeURIComponent(p.name)}/settings`)}>
						{#snippet end()}
							<Remove
								what="project {p.name}"
								action="project-remove"
								body={{ name: p.name }}
								message="Its settings, members, and stored keys are removed from Grok Work. The folder on the server stays."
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
