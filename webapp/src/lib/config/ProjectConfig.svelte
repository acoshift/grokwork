<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { open } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import { Btn, Empty, Field, Row, Section } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import ItemSheet from './ItemSheet.svelte';
	import Remove from './Remove.svelte';
	import { DEPLOY_CAPS, PROJECT, TEMPLATES, type Conf } from './schema';
	import SettingsFrame from './SettingsFrame.svelte';

	let { project }: { project: string } = $props();
	const conf = new Resource<Conf>(() => '/config', { live: ['config'] });
	const reload = () => conf.reload();
	const base = $derived(path('projects', project, 'settings'));
	const pick = (c: Conf) => (c.projects as Conf[] | null)?.find((p) => p.name === project);
	const list = <T,>(v: unknown) => (v as T[] | null) ?? [];

	interface Team {
		key: string;
		label?: string;
		capabilities?: string;
		members?: string[];
		templateUnknown?: boolean;
	}
	interface Env {
		name: string;
		requireCapability?: string;
		allowedRefs?: string;
		stepTimeoutMaxMs?: number;
		keys?: { key: string; secret?: boolean }[];
	}
	const role = (v?: string) => TEMPLATES.find((t) => t.value === v)?.label ?? v ?? '';
	const ROLES = [{ value: '', label: 'Project default' }, ...TEMPLATES];
	const people = (c: Conf) => {
		const roles = new Map(list<{ id: string; template: string }>(c.capabilityByUser).map((x) => [x.id, x.template]));
		const direct = list<string>(c.allowedUserIds);
		// A role with no membership grants nothing, but it is stored, so it is shown.
		return [...direct.map((id) => ({ id, role: roles.get(id), member: true })), ...[...roles].filter(([id]) => !direct.includes(id)).map(([id, r]) => ({ id, role: r, member: false }))];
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
					if (!(Number(v) >= 0)) throw new Error('Deadlines are minutes.');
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
					const [name, ...rest] = l.split('|');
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
	{#snippet extra(pane, c)}
		{#if pane === 'general'}
			<Section>
				<Row title="Remove this project" sub="The folder on the server stays.">
					{#snippet end()}
						<Remove
							what="project {project}"
							action="project-remove"
							body={{ name: project }}
							message="Its settings, members, and stored keys are removed from Grok Work."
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
						asks={[{ key: 'id', label: 'Account ID', mono: true, help: 'A Discord ID, or google: or github: and the numeric ID.' }, { key: 'template', label: 'Role', options: ROLES, optional: true }]}
						saved={reload}
					/>
				{/snippet}
				{#each people(c) as p (p.id)}
					<Row title={p.id} mono sub={p.member ? role(p.role) || 'Project default' : `${role(p.role)}, only if they are a member through a team`}>
						{#snippet end()}
							<ItemSheet label="Role" title="Role for {p.id}" ok="Save" action="project-capability-user" extra={{ project, id: p.id }} asks={[{ key: 'template', label: 'Role', options: TEMPLATES, value: p.role || 'builder' }]} saved={reload} />
							<Remove what={p.id} action={p.member ? 'project-members-remove' : 'project-capability-user-remove'} body={{ project, id: p.id }} message={p.member ? 'They lose access unless a team gives it.' : undefined} saved={reload} />
						{/snippet}
					</Row>
				{:else}<Empty title="No direct members" />{/each}
			</Section>
			{#each list<Team>(c.teams) as t (t.key)}
				<Section title={t.label || t.key} foot={t.templateUnknown ? 'This team’s role no longer exists, so its members can do nothing.' : role(t.capabilities) || 'Project default'}>
					{#snippet actions()}
						<ItemSheet label="Add" title="Add to {t.label || t.key}" action="project-team-member-add" extra={{ project, key: t.key }} asks={[{ key: 'id', label: 'Account ID', mono: true }]} saved={reload} />
						<ItemSheet label="Edit" title="Edit {t.label || t.key}" ok="Save" action="project-team-set" extra={{ project, key: t.key }} asks={[{ key: 'label', label: 'Name', value: t.label, optional: true }, { key: 'capabilities', label: 'Role', options: ROLES, value: t.capabilities, optional: true }]} saved={reload} />
						<Remove what="team {t.label || t.key}" action="project-team-remove" body={{ project, key: t.key }} message="Its members lose the access it gives." saved={reload} />
					{/snippet}
					{#each t.members ?? [] as m (m)}
						<Row title={m} mono>{#snippet end()}<Remove what={m} action="project-team-member-remove" body={{ project, key: t.key, id: m }} saved={reload} />{/snippet}</Row>
					{:else}<Empty title="No one yet" />{/each}
				</Section>
			{/each}
			<div>
				<ItemSheet label="New team" title="New team" action="project-team-set" extra={{ project }} asks={[{ key: 'key', label: 'Key', mono: true, help: 'Short, and fixed once made.' }, { key: 'label', label: 'Name', optional: true }, { key: 'capabilities', label: 'Role', options: ROLES, optional: true }]} saved={reload} />
			</div>
		{:else if pane === 'errors'}
			<div>
				<Btn
					confirm={{ title: 'Make a deploys.app token?', message: 'Uses the server’s deploys.app login and stores the token for this project.', ok: 'Make token' }}
					done="Token stored."
					onclick={async () => {
						await post('/config/project-errors-deploys-generate-token', { project });
						await reload();
					}}>Make a deploys.app token…</Btn
				>
			</div>
		{:else if pane === 'storage'}
			<Section title="Now" foot={c.storageDisabled ? 'Files are off for this project.' : c.storageInherited ? 'Uses the global storage.' : c.storageBackend ? 'Uses its own storage.' : 'No storage is connected.'} padded>
				<div class="hrow">
					{#if !c.storageInherited}<Btn confirm={{ title: 'Use the global storage?', message: 'This project’s own storage settings are removed. The files stay where they are.', ok: 'Use global' }} done="Saved." onclick={storage('clear')}>Use the global storage…</Btn>{/if}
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
		{:else if pane === 'verify'}
			<Section title="Checks a session can run" padded>
				<Field label="One per line: name|command, then |time limit in milliseconds if needed" rows={8} mono bind:value={() => verify ?? String(c.verifyCommands ?? ''), (v) => (verify = v)} />
				<div class="hrow end">
					<Btn onclick={async () => { verify = (await post<{ text?: string }>('/config/project-verify-generate', { project })).text ?? ''; }}>Suggest from the repository</Btn>
					{#if verify !== undefined}<Btn onclick={() => (verify = undefined)}>Undo changes</Btn><Btn primary busy={busy === 'verify'} onclick={saveVerify}>Save</Btn>{/if}
				</div>
			</Section>
		{:else if pane === 'deploys'}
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
								{ key: 'stepTimeoutMaxMs', label: 'Longest step (milliseconds)', number: true, value: String(e.stepTimeoutMaxMs ?? ''), optional: true }
							]}
							saved={reload}
						/>
						<ItemSheet label="Add variable" title="Add a variable to {e.name}" action="project-deploy-var" extra={{ project, env: e.name }} asks={[{ key: 'key', label: 'Name', mono: true }, { key: 'value', label: 'Value', mono: true, optional: true }, { key: 'secret', label: 'Hide it in logs', toggle: true, value: 'true' }]} saved={reload} />
						<Remove what="environment {e.name}" action="project-deploy-env-remove" body={{ project, env: e.name }} message="Its variables are removed too." saved={reload} />
					{/snippet}
					<Row title="Who can deploy" trail={DEPLOY_CAPS.find((d) => d.value === (e.requireCapability ?? ''))?.label ?? e.requireCapability} />
					<Row title="Branches allowed" trail={e.allowedRefs?.split('\n').join(', ') || 'Main branch only'} />
					{#each e.keys ?? [] as k (k.key)}
						<Row title={k.key} mono sub={k.secret ? 'Hidden in logs' : ''}>{#snippet end()}<Remove what={k.key} action="project-deploy-var-remove" body={{ project, env: e.name, key: k.key }} saved={reload} />{/snippet}</Row>
					{/each}
				</Section>
			{/each}
			<div>
				<ItemSheet label="New environment" title="New environment" action="project-deploy-env" extra={{ project }} asks={[{ key: 'env', label: 'Name', mono: true, help: 'The name the pipeline file uses.' }, { key: 'requireCapability', label: 'Who can deploy', options: DEPLOY_CAPS, optional: true }]} saved={reload} />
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
