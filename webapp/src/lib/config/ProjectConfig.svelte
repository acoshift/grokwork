<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { plural } from '#lib/format.ts';
	import { open, param } from '#lib/nav.ts';
	import type { ChecksFiles, GrokOriginStatus } from '#lib/types.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import { Btn, Empty, Field, KV, Row, Section, Status } from '#lib/ui/index.ts';
	import { act, dialogs } from '#lib/ui/dialogs.svelte.ts';
	import ChecksFile from './ChecksFile.svelte';
	import ItemSheet from './ItemSheet.svelte';
	import Remove from './Remove.svelte';
	import { DEPLOY_CAPS, PROJECT, roles, TEMPLATES, type Conf } from './schema';
	import SettingsFrame from './SettingsFrame.svelte';

	let { project }: { project: string } = $props();
	const conf = new Resource<Conf>(() => withQuery('/config', { project }), { live: ['config'] });
	const origin = new Resource<GrokOriginStatus>(() => (param('pane') === 'repo' && conf.data ? path('config', 'projects', project, 'grok-origin') : null));
	const checks = new Resource<ChecksFiles>(() => (param('pane') === 'checks' ? path('projects', project, 'checks-file') : null), { live: ['ship'] });
	const reload = async () => {
		await conf.reload();
		if (param('pane') === 'repo') await origin.reload();
	};
	const base = $derived(path('projects', project, 'settings'));
	const pick = (c: Conf) => {
		const row = (c.projects as Conf[] | null)?.find((p) => p.name === project);
		return row && { ...row, channels: list<{ project: string }>(c.channels).filter((x) => x.project === project), features: c.features, globalStorage: (c.storage as Conf | undefined)?.configured };
	};
	const list = <T,>(v: unknown) => (v as T[] | null) ?? [];

	/** DefaultDeployStepTimeoutMaxMs. The server sends it when none is set. */
	const STEP_MAX = 3_600_000;
	interface Repo {
		name: string;
		state: 'ready' | 'cloning' | 'failed';
		remote?: string;
		spec?: string;
		branch?: string;
		error?: string;
	}
	interface Team {
		key: string;
		label?: string;
		capabilities?: string;
		templateUnknown?: boolean;
		can?: string[];
		people?: { id: string; name?: string }[];
	}
	interface Member {
		id: string;
		name?: string;
		template?: string;
		templateUnknown?: boolean;
		direct?: boolean;
		via?: string;
		/** Has a role and no membership, so it grants nothing. */
		inert?: boolean;
		can?: string[];
	}
	interface Access {
		members?: Member[];
		teams?: Team[];
		templates?: { name: string; can?: string[] }[];
		defaultTemplate?: string;
	}
	interface Env {
		name: string;
		requireCapability?: string;
		allowedRefs?: string;
		stepTimeoutMaxMs?: number;
		keys?: { key: string; secret?: boolean }[];
	}
	const role = (v?: string) => TEMPLATES.find((t) => t.value === v)?.label ?? v ?? '';
	const access = (c: Conf) => (c.access as Access | undefined) ?? {};
	const standard = (c: Conf) => `Project default (${role(access(c).defaultTemplate)})`;
	/** The project's roles, with the one in use even when it no longer exists. */
	const choices = (c: Conf, now = '') => {
		const known = [{ value: '', label: standard(c) }, ...roles(c)];
		return known.some((r) => r.value === now) ? known : [...known, { value: now, label: `${now} (unknown)` }];
	};
	const does = (c: Conf, r: { template?: string; capabilities?: string; templateUnknown?: boolean; can?: string[] }) => {
		const name = r.template || r.capabilities;
		return r.templateUnknown ? `${name}: this role no longer exists, so it allows nothing` : `${name ? role(name) : standard(c)}: ${r.can?.join(', ') || 'nothing'}`;
	};

	let sla = $state<Record<string, string>>({});
	let verify = $state<string>();
	let busy = $state('');
	async function saveSla(rows: { severity: string; firstResponse: string; resolution: string }[]) {
		busy = 'sla';
		const ok = await act(async () => {
			const out: Record<string, Conf> = {};
			for (const r of rows) {
				const t: Conf = {};
				for (const [k, key] of [['firstResponse', 'firstResponseMinutes'], ['resolution', 'resolutionMinutes']] as const) {
					const v = (sla[`${r.severity}|${k}`] ?? r[k]).trim();
					if (!v) continue;
					if (!/^\d+$/.test(v)) throw new Error('Deadlines are whole minutes.');
					t[key] = Number(v);
				}
				out[r.severity] = t;
			}
			await post('/config/project-sla', { project, sla: out });
			await reload();
		}, 'Saved.');
		if (ok) sla = {};
		busy = '';
	}
	async function saveVerify() {
		busy = 'verify';
		const ok = await act(async () => {
			const commands = (verify ?? '')
				.split('\n')
				.map((l) => l.trim())
				.filter((l) => l && !l.startsWith('#'))
				.map((l) => {
					// The command itself may hold a pipe, so only a final number is the limit.
					const colon = l.indexOf(':');
					const [name, ...rest] = l.includes('|') || colon < 1 ? l.split('|') : [l.slice(0, colon), l.slice(colon + 1)];
					const timeout = rest.length > 1 && /^\s*\d+\s*$/.test(rest.at(-1)!) ? Number(rest.pop()) : 0;
					const command = rest.join('|').trim();
					if (!name.trim() || !command) throw new Error(`“${l}” should be written as name|command.`);
					return { name: name.trim(), command, ...(timeout ? { timeoutMs: timeout } : {}) };
				});
			await post('/config/project-verify', { project, commands });
			await reload();
		}, 'Saved.');
		if (ok) verify = undefined;
		busy = '';
	}
	const storage = (action: string) => async () => {
		await post('/config/project-storage', { project, action });
		await reload();
	};
</script>

<SettingsFrame title="Settings" subtitle={project} {base} back={path('projects', project)} panes={PROJECT} of={conf} {pick} {project}>
	{#snippet lead(pane, c)}
		{#if pane === 'repo' && c.repositories}
			{const repos = $derived(list<Repo>(c.repositories))}
			<Section title="Repositories" foot="One session can change several of them.">
				{#snippet actions()}
					<ItemSheet
						label="Add repository…"
						title="Add a repository"
						action="project-repo-add"
						extra={{ project }}
						asks={[
							{ key: 'remote', label: 'Git repository', mono: true, placeholder: 'https://github.com/owner/name.git', help: 'Cloned with the server’s own Git login.' },
							{ key: 'branch', label: 'Branch', mono: true, optional: true, help: 'Empty uses the repository’s default.' }
						]}
						saved={reload}
					/>
				{/snippet}
				{#each repos as r (r.name)}
					<Row title={r.name} mono sub={r.error || r.remote}>
						{#snippet meta()}{#if r.state === 'cloning'}<Status text="cloning" as="active" />{:else if r.state === 'failed'}<Status text="clone failed" />{/if}{/snippet}
						{#snippet end()}
							{#if r.state === 'failed'}<Btn onclick={async () => (await post('/config/project-repo-add', { project, remote: r.spec, branch: r.branch }), reload())}>Retry</Btn>{/if}
							{#if r.state !== 'cloning'}
								<Remove what="repository {r.name}" action="project-repo-remove" body={{ project, repo: r.name }} message={r.state === 'failed' ? undefined : 'Its folder is moved away on the server, and nothing is deleted. Sessions that use it must be finished first.'} saved={reload} />
							{/if}
						{/snippet}
					</Row>
				{:else}<Row sub="No repository yet. Sessions can start once there is one." />{/each}
			</Section>
		{/if}
	{/snippet}
	{#snippet extra(pane, c)}
		{#if pane === 'general'}
			<Section>
				<KV label="Folder" value={String(c.path ?? '')} mono />
				<Row title="Remove this project" sub="The folder on the server, sessions, and history stay.">
					{#snippet end()}
						<Remove
							what="project {project}"
							action="project-remove"
							body={{ name: project }}
							message="Its settings, members, channels, and stored keys are removed from Grok Work."
							saved={async () => {
								await shell.projects?.reload();
								await open('/');
							}}
						/>
					{/snippet}
				</Row>
			</Section>
		{:else if pane === 'people'}
			<Section title="Members" foot="A project with no members and no team is closed to everyone but admins.">
				{#snippet actions()}
					<ItemSheet
						label="Add member"
						title="Add a member"
						action="project-members-add"
						extra={{ project }}
						asks={[{ key: 'id', label: 'Account ID', mono: true, help: 'A Discord ID, or google: or github: and the numeric ID.' }, { key: 'template', label: 'Role', options: choices(c), optional: true }]}
						saved={reload}
					/>
				{/snippet}
				{#each access(c).members ?? [] as p (p.id)}
					<Row title={p.name || p.id} mono={!p.name} sub={p.inert ? `${role(p.template)}, but not a member, so they have no access` : does(c, p)}>
						{#snippet meta()}{#if p.name}<span class="mono">{p.id}</span>{/if}{#if p.via}<span>{p.via}</span>{/if}{#if p.inert}<Status text="no access" as="warning" />{/if}{/snippet}
						{#snippet end()}
							{#if p.inert}<Btn done="Added." onclick={async () => (await post('/config/project-members-add', { project, id: p.id }), reload())}>Add as member</Btn>{/if}
							<ItemSheet label="Role" title="Role for {p.id}" ok="Save" action="project-capability-user" extra={{ project, id: p.id }} asks={[{ key: 'template', label: 'Role', options: choices(c, p.template), value: p.template ?? '', optional: true }]} saved={reload} />
							{#if p.direct}<Remove what={p.name || p.id} action="project-members-remove" body={{ project, id: p.id }} message="They lose access unless a team gives it." saved={reload} />
							{:else if p.template}<Remove what="the role of {p.name || p.id}" action="project-capability-user-remove" body={{ project, id: p.id }} saved={reload} />{/if}
						{/snippet}
					</Row>
				{:else}<Empty title="No members" />{/each}
			</Section>
			{#each access(c).teams ?? [] as t (t.key)}
				<Section title={t.label || t.key} foot={does(c, t)}>
					{#snippet actions()}
						<ItemSheet label="Add" title="Add to {t.label || t.key}" action="project-team-member-add" extra={{ project, key: t.key }} asks={[{ key: 'id', label: 'Account ID', mono: true }]} saved={reload} />
						<ItemSheet label="Edit" title="Edit {t.label || t.key}" ok="Save" action="project-team-set" extra={{ project, key: t.key }} asks={[{ key: 'label', label: 'Name', value: t.label, optional: true }, { key: 'capabilities', label: 'Role', options: choices(c, t.capabilities), value: t.capabilities, optional: true }]} saved={reload} />
						<Remove what="team {t.label || t.key}" action="project-team-remove" body={{ project, key: t.key }} message="Its members lose the access it gives." saved={reload} />
					{/snippet}
					{#each t.people ?? [] as m (m.id)}
						<Row title={m.name || m.id} mono={!m.name} sub={m.name ? m.id : ''}>{#snippet end()}<Remove what={m.name || m.id} action="project-team-member-remove" body={{ project, key: t.key, id: m.id }} saved={reload} />{/snippet}</Row>
					{:else}<Empty title="No one yet" />{/each}
				</Section>
			{/each}
			<div>
				<ItemSheet label="New team" title="New team" action="project-team-set" extra={{ project }} asks={[{ key: 'key', label: 'Key', mono: true, help: 'Short, and fixed once made.' }, { key: 'label', label: 'Name', optional: true }, { key: 'capabilities', label: 'Role', options: choices(c), optional: true }]} saved={reload} />
			</div>
			<Section title="What each role can do">
				{#each access(c).templates ?? [] as t (t.name)}<Row title={role(t.name)} sub={t.can?.join(', ') || 'nothing'} />{/each}
			</Section>
		{:else if pane === 'repo'}
			{#if origin.data}
				<Section title="Grok Origin" foot={origin.data.detail}><Row title="Connection to the saved repository" trail={origin.data.label} /></Section>
			{/if}
			<Section title="Discord channels" foot="A message in one of these starts work in this project.">
				{#snippet actions()}<ItemSheet label="Add channel" title="Add a channel" action="channel-add" extra={{ project }} asks={[{ key: 'channelId', label: 'Channel ID', mono: true }]} saved={reload} />{/snippet}
				{#each list<{ channelId: string }>(c.channels) as ch (ch.channelId)}
					<Row title={ch.channelId} mono>{#snippet end()}<Remove what="channel {ch.channelId}" action="channel-remove" body={{ channelId: ch.channelId }} saved={reload} />{/snippet}</Row>
				{:else}<Empty title="No channels" />{/each}
			</Section>
		{:else if pane === 'errors'}
			<div>
				<Btn
					disabled={!c.deploysErrorsProject}
					confirm={{ title: 'Make a deploys.app token?', message: `Uses the server’s deploys.app login, and stores a token for ${c.deploysErrorsProject} here in place of the one now stored.`, ok: 'Make token' }}
					onclick={async () => {
						const r = await post<{ expiresAt?: string }>('/config/project-errors-deploys-generate-token', { project });
						await reload();
						dialogs.say(r.expiresAt ? `Token stored. It ends ${new Date(r.expiresAt).toLocaleString('en')}.` : 'Token stored.');
					}}>Make a deploys.app token…</Btn
				>
				{#if !c.deploysErrorsProject}<p class="sec small">Save the deploys.app project first.</p>{/if}
			</div>
		{:else if pane === 'storage'}
			<Section title="Now" foot={c.storageDisabled ? 'Files are off for this project.' : c.storageInherited ? 'Uses the global storage.' : c.storageBackend ? 'Uses its own storage.' : 'No storage is connected.'} padded>
				{const now = $derived((c.storageEffective ?? {}) as Record<string, string>)}
				{#if now.backend}<KV label="Files go to" value={now.backend === 'gdrive' ? `Google Drive folder ${now.driveFolderId}` : `gs://${[now.bucket, now.prefix].filter(Boolean).join('/')}`} mono />{/if}
				{#if now.isolation}<KV label="This project’s own folder in it" value={now.isolation} mono />{/if}
				{#if c.storageWarning}<p class="del">{c.storageWarning}</p>{/if}
				<div class="hrow">
					{#if c.storageDisabled || c.storageSource === 'override'}<Btn confirm={{ title: c.globalStorage ? 'Use the global storage?' : 'Remove this project’s storage settings?', message: `This project’s own storage settings are removed. The files stay where they are.${c.globalStorage ? '' : ' There is no global storage, so it will have no files page.'}`, ok: c.globalStorage ? 'Use global' : 'Remove' }} done="Saved." onclick={storage('clear')}>{c.globalStorage ? 'Use the global storage…' : 'Remove these settings…'}</Btn>{/if}
					{#if !c.storageDisabled}<Btn danger confirm={{ title: 'Turn off files for this project?', ok: 'Turn off', danger: true }} done="Saved." onclick={storage('disable')}>Turn off files…</Btn>{/if}
				</div>
			</Section>
		{:else if pane === 'sla'}
			{const rows = $derived(list<{ severity: string; firstResponse: string; resolution: string }>(c.sla))}
			<Section title="Minutes allowed, by severity" foot="An empty field sets no deadline.">
				<table>
					<thead><tr><th scope="col">Severity</th><th scope="col">First response</th><th scope="col">Resolution</th></tr></thead>
					<tbody>
						{#each rows as r (r.severity)}
							<tr>
								<th scope="row">{r.severity}</th>
								{#each ['firstResponse', 'resolution'] as const as k (k)}
									<td><input inputmode="numeric" aria-label="{k === 'resolution' ? 'Resolution' : 'First response'} for {r.severity}" bind:value={() => sla[`${r.severity}|${k}`] ?? r[k], (v) => (sla[`${r.severity}|${k}`] = v)} /></td>
								{/each}
							</tr>
						{/each}
					</tbody>
				</table>
			</Section>
			{#if Object.keys(sla).length}<div class="hrow end"><Btn onclick={() => (sla = {})}>Undo changes</Btn><Btn primary busy={busy === 'sla'} onclick={() => saveSla(rows)}>Save</Btn></div>{/if}
		{:else if pane === 'checks'}
			<ChecksFile {project} of={checks} />
			{const set = $derived(String(c.verifyCommands ?? ''))}
			{#if set || verify !== undefined || checks.data?.repos.some((r) => !r.found)}
				<Section title="Commands for sessions without that file" foot="Used only when none of the session’s repositories has the file." padded>
					<Field label="One per line: name | command, then | time limit in milliseconds if needed" help="Name one api/test to run it in the repository api. They run in the session’s own worktree, from the session page or with @Grok /verify. A line that starts with # is a note." rows={6} mono bind:value={() => verify ?? set, (v) => (verify = v)} />
					<div class="hrow end">
						<Btn onclick={async () => { verify = (await post<{ text?: string }>('/config/project-verify-generate', { project })).text ?? ''; }}>Suggest from the repository</Btn>
						{#if verify !== undefined}<Btn onclick={() => (verify = undefined)}>Undo changes</Btn><Btn primary busy={busy === 'verify'} onclick={saveVerify}>Save</Btn>{/if}
					</div>
				</Section>
			{/if}
		{:else if pane === 'deploys'}
			{#if !(c.features as { deploy?: boolean } | undefined)?.deploy}<p class="sec small">Deploys are off on this server. Turn them on with webAuth.features.deploy in config.json.</p>{/if}
			<p class="sec small">The steps are in {c.deployManifestPath || '.grokwork/deploy.yaml'} in the repository, read from the commit being deployed. An environment works once it is added here.</p>
			{#each list<Env>(c.deployEnvs) as e (e.name)}
				<Section title={e.name}>
					{#snippet actions()}
						<ItemSheet
							label="Edit"
							title="Edit {e.name}"
							ok="Save"
							action="project-deploy-env"
							extra={{ project, env: e.name }}
							asks={[
								{ key: 'requireCapability', label: 'Who can deploy', options: DEPLOY_CAPS, value: e.requireCapability, optional: true },
								{ key: 'allowedRefs', label: 'Branches allowed, one per line', lines: true, mono: true, value: e.allowedRefs, optional: true, help: 'Empty allows only the main branch. * allows any.' },
								{ key: 'stepTimeoutMaxMs', label: 'Longest a step may run (minutes)', number: true, minutes: true, value: e.stepTimeoutMaxMs && e.stepTimeoutMaxMs !== STEP_MAX ? String(e.stepTimeoutMaxMs / 60_000) : '', optional: true, help: 'Empty is 60.' }
							]}
							saved={reload}
						/>
						<ItemSheet label="Add variable" title="Add a variable to {e.name}" action="project-deploy-var" extra={{ project, env: e.name }} asks={[{ key: 'key', label: 'Name', mono: true }, { key: 'value', label: 'Value', secret: true }, { key: 'secret', label: 'Hide it in logs', toggle: true, value: 'true' }]} saved={reload} />
						<Remove what="environment {e.name}" action="project-deploy-env-remove" body={{ project, env: e.name }} message="Its variables are removed too." saved={reload} />
					{/snippet}
					<Row title="Who can deploy" trail={DEPLOY_CAPS.find((d) => d.value === (e.requireCapability ?? ''))?.label ?? e.requireCapability} />
					<Row title="Branches allowed" trail={e.allowedRefs?.split('\n').join(', ') || 'Main branch only'} />
					{#if e.stepTimeoutMaxMs}<Row title="Longest a step may run" trail={plural(e.stepTimeoutMaxMs / 60_000, 'minute')} />{/if}
					{#each e.keys ?? [] as k (k.key)}
						<Row title={k.key} mono sub={k.secret ? 'Hidden in logs' : ''}>{#snippet end()}<ItemSheet icon="pencil" label="Change {k.key}" title="Change {k.key} in {e.name}" ok="Save" action="project-deploy-var" extra={{ project, env: e.name, key: k.key }} asks={[{ key: 'value', label: 'New value', secret: true, optional: true, help: 'Empty keeps the stored value.' }, { key: 'secret', label: 'Hide it in logs', toggle: true, value: String(!!k.secret) }]} saved={reload} /><Remove what={k.key} action="project-deploy-var-remove" body={{ project, env: e.name, key: k.key }} saved={reload} />{/snippet}</Row>
					{/each}
				</Section>
			{/each}
			<div>
				<ItemSheet label="New environment" title="New environment" action="project-deploy-env" extra={{ project }} asks={[{ key: 'env', label: 'Name', mono: true, help: 'The name the pipeline file uses.' }, { key: 'requireCapability', label: 'Who can deploy', options: DEPLOY_CAPS, optional: true }, { key: 'allowedRefs', label: 'Branches allowed, one per line', lines: true, mono: true, optional: true, help: 'Empty allows only the main branch. * allows any.' }]} saved={reload} />
			</div>
		{:else if pane === 'actions'}
			{const repos = $derived(list<{ owner: string; repo: string }>(c.githubRepos).map((r) => `${r.owner}/${r.repo}`))}
			<Section title="Workflow rules" foot="A workflow with a rule can only be started from the branches listed.">
				{#snippet actions()}
					<ItemSheet label="Add rule" title="Add a workflow rule" action="project-actions-rule" extra={{ project }} asks={[{ key: 'repo', label: 'Repository', optional: true, options: [{ value: '', label: 'Any' }, ...repos.map((r) => ({ value: r, label: r }))] }, { key: 'workflow', label: 'Workflow file', mono: true }, { key: 'branches', label: 'Branches, one per line', lines: true, mono: true }]} saved={reload} />
				{/snippet}
				{#each list<{ repo: string; workflow: string; branches: string[] }>(c.actionsRules) as r (r.repo + r.workflow)}
					<Row title={r.workflow} mono sub="{r.repo || 'Any repository'}, {r.branches.join(', ')}">{#snippet end()}<Remove what="the rule for {r.workflow}" action="project-actions-rule-remove" body={{ project, repo: r.repo, workflow: r.workflow }} saved={reload} />{/snippet}</Row>
				{:else}<Empty title="No rules" />{/each}
			</Section>
		{/if}
	{/snippet}
</SettingsFrame>

<style>
	table {
		width: 100%;
		border-collapse: collapse;
	}
	th {
		padding: 8px 16px;
		text-align: left;
		font-weight: 500;
		text-transform: capitalize;
	}
	thead th {
		color: var(--sec);
		font-size: 12px;
		text-transform: none;
	}
	tbody tr {
		border-top: 0.5px solid var(--line);
	}
	td {
		padding: 5px;
	}
	input {
		width: 100%;
		min-width: 60px;
		min-height: 38px;
		padding: 4px 10px;
		border: 0;
		border-radius: 9px;
		background: var(--fill);
		font-size: 16px;
	}
	.end {
		justify-content: flex-end;
	}
	:global([data-ui='mac']) input {
		min-height: 26px;
		border-radius: 6px;
		font-size: 13px;
	}
</style>
