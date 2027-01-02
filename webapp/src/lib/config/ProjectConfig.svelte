<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { plural } from '#lib/format.ts';
	import { open, param, to } from '#lib/nav.ts';
	import type { ChecksFiles, DeployWorkflow, GrokOriginStatus, SpendReport } from '#lib/types.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import { Act, Avatar, Btn, Empty, KV, Menu, Row, Section, Status, type MenuItem } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import AskSheet, { type Ask, type AskSpec } from './AskSheet.svelte';
	import ChecksFile from './ChecksFile.svelte';
	import DeployWorkflows from './DeployWorkflows.svelte';
	import GitHubApp from './GitHubApp.svelte';
	import ItemSheet from './ItemSheet.svelte';
	import Remove from './Remove.svelte';
	import { DEPLOY_CAPS, PROJECT, roles, slaForm, TEMPLATES, type Conf } from './schema';
	import Secrets from './Secrets.svelte';
	import SettingsFrame from './SettingsFrame.svelte';

	let { project }: { project: string } = $props();
	const conf = new Resource<Conf>(() => withQuery('/config', { project }), { live: ['config'] });
	const origin = new Resource<GrokOriginStatus>(() => (param('pane') === 'repo' && conf.data ? path('config', 'projects', project, 'grok-origin') : null));
	const checks = new Resource<ChecksFiles>(() => (param('pane') === 'checks' ? path('projects', project, 'checks-file') : null), { live: ['ship'] });
	const rules = $derived(['rules', 'actions'].includes(param('pane')));
	const spend = new Resource<SpendReport>(() => (rules ? path('projects', project, 'spend') : null));
	const reload = async () => {
		await conf.reload();
		if (param('pane') === 'repo') await origin.reload();
	};
	const base = $derived(path('projects', project, 'settings'));
	/** Only known here while there is a limit. */
	const spent = () => {
		const l = spend.data?.limit;
		return l && `${l.minimum ? 'At least ' : ''}${'$' + l.usedUsd.toFixed(2)} used this month`;
	};
	const pick = (c: Conf) => {
		const row = (c.projects as Conf[] | null)?.find((p) => p.name === project);
		return row && { ...row, channels: list<{ project: string }>(c.channels).filter((x) => x.project === project), features: c.features, discordEnabled: c.discordEnabled, globalStorage: (c.storage as Conf | undefined)?.configured, spentNow: spent() };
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

	const ships = (can: string[] = []) => can.includes('sessions') && can.includes('github');
	/** As Capabilities.CanMergePRs on the server. Closing one needs `github`. */
	const noMerge = (can: string[]) => (can.includes('github') || can.includes('merge') ? '' : ', or merge or close pull requests');
	/** What a role means for the person. It reads the capabilities, because a project
	 * can give a built-in name other ones. */
	const means = (can: string[] = []) =>
		ships(can)
			? 'Starts work that changes code.'
			: can.includes('escalate') || can.includes('safe ops')
				? `Asks questions and investigates, also with commands on this server. Cannot start work that changes code${noMerge(can)}.`
				: can.includes('investigate')
					? `Asks questions and opens cases. Cannot start work that changes code${noMerge(can)}.`
					: 'Reads the project.';
	const standardShips = (c: Conf) => ships(access(c).templates?.find((t) => t.name === access(c).defaultTemplate)?.can);

	let asking = $state.raw<AskSpec>();
	const ask = (title: string, action: string, asks: Ask[], extra: Conf = {}, ok?: string) => (asking = { title, action, asks, ok, extra: { project, ...extra }, saved: reload });
	const send = (action: string, body: Conf) => async () => {
		await post('/config/' + action, { project, ...body });
		await reload();
	};
	const addMember = (c: Conf) => ask('Add a member', 'project-members-add', [{ key: 'id', label: 'Account ID', mono: true, help: 'A Discord ID, or google: or github: and the numeric ID.' }, { key: 'template', label: 'Role', options: choices(c), optional: true }]);
	const addTeam = (c: Conf) => ask('New team', 'project-team-set', [{ key: 'key', label: 'Key', mono: true, help: 'Short, and fixed once made.' }, { key: 'label', label: 'Name', optional: true }, { key: 'capabilities', label: 'Role', options: choices(c), optional: true }]);
	const addSecret = () => ask('Add a secret', 'project-secret', [{ key: 'key', label: 'Name', mono: true, placeholder: 'TEST_DB_URL' }, { key: 'value', label: 'Value', secret: true, rows: 3, help: 'At least 8 characters. Paste a key with several lines as it is.' }]);
	const addEnv = () =>
		ask('New environment', 'project-deploy-env', [
			{ key: 'env', label: 'Name', mono: true, help: 'The name the pipeline file uses.' },
			{ key: 'requireCapability', label: 'Who can deploy', options: DEPLOY_CAPS, optional: true },
			{ key: 'allowedRefs', label: 'Branches allowed, one per line', lines: true, mono: true, optional: true, help: 'Empty allows only the main branch. * allows any.' }
		]);

	const memberMenu = (c: Conf, p: Member): MenuItem[] => {
		const name = p.name || p.id;
		const gone: MenuItem | undefined = p.direct
			? { label: 'Remove…', danger: true, confirm: { title: `Remove ${name}?`, message: 'They lose access unless a team gives it.', ok: 'Remove', danger: true }, onclick: send('project-members-remove', { id: p.id }) }
			: p.template
				? { label: 'Remove the role…', danger: true, confirm: { title: `Remove the role of ${name}?`, ok: 'Remove', danger: true }, onclick: send('project-capability-user-remove', { id: p.id }) }
				: undefined;
		return [
			...(p.inert ? [{ label: 'Add as a member', done: 'Added.', onclick: send('project-members-add', { id: p.id }) }] : []),
			{ label: 'Change the role…', onclick: () => ask(`Role for ${name}`, 'project-capability-user', [{ key: 'template', label: 'Role', options: choices(c, p.template), value: p.template ?? '', optional: true }], { id: p.id }, 'Save') },
			...(gone ? [gone] : [])
		];
	};
	const teamMenu = (c: Conf, t: Team): MenuItem[] => {
		const name = t.label || t.key;
		return [
			{ label: 'Add a person…', onclick: () => ask(`Add to ${name}`, 'project-team-member-add', [{ key: 'id', label: 'Account ID', mono: true }], { key: t.key }) },
			{ label: 'Change the name or role…', onclick: () => ask(`Edit ${name}`, 'project-team-set', [{ key: 'label', label: 'Name', value: t.label, optional: true }, { key: 'capabilities', label: 'Role', options: choices(c, t.capabilities), value: t.capabilities, optional: true }], { key: t.key }, 'Save') },
			{ label: 'Remove the team…', danger: true, gap: true, confirm: { title: `Remove team ${name}?`, message: 'Its members lose the access it gives.', ok: 'Remove', danger: true }, onclick: send('project-team-remove', { key: t.key }) }
		];
	};
	const storage = (action: string) => async () => {
		await post('/config/project-storage', { project, action });
		await reload();
	};
</script>

<AskSheet bind:spec={asking} />

<SettingsFrame
	title={project}
	subtitle="Settings of this project"
	wideTitle="{project} settings"
	{base}
	back={path('projects', project)}
	panes={PROJECT}
	of={conf}
	{pick}
	{project}
	moved={{ actions: 'rules' }}
	more={(pane, c) => (pane === 'sla' ? [slaForm(c)] : [])}
>
	{#snippet actions(pane, c)}
		{#if pane === 'people'}
			<Menu icon="plus" label="Add" items={[{ label: 'Add a member…', onclick: () => addMember(c) }, { label: 'New team…', onclick: () => addTeam(c) }]} />
		{:else if pane === 'secrets'}<Act icon="plus" label="Add a secret" onclick={addSecret} />
		{:else if pane === 'deploys'}<Act icon="plus" label="New environment" onclick={addEnv} />{/if}
	{/snippet}
	{#snippet lead(pane, c)}
		{#if pane === 'people'}
			{const all = $derived(access(c))}
			{const direct = $derived((all.members ?? []).filter((m) => m.direct || m.inert || !m.via))}
			{#each all.teams ?? [] as t (t.key)}
				<Section title={t.label || t.key} foot={t.templateUnknown ? does(c, t) : undefined}>
					{#snippet actions()}<span class="sec small">{t.capabilities ? role(t.capabilities) : standard(c)}</span><span class="flat"><Menu items={teamMenu(c, t)} label="Change {t.label || t.key}" /></span>{/snippet}
					{#each t.people ?? [] as m (m.id)}
						{const own = $derived(all.members?.find((x) => x.id === m.id && x.template))}
						<Row title={m.name || m.id} mono={!m.name} sub={[m.name && m.id, own && `also ${role(own.template)}`].filter(Boolean).join(', ')}>
							{#snippet lead()}<Avatar id={m.id} name={m.name} size={36} />{/snippet}
							{#snippet end()}<span class="flat"><Menu
								label="Change {m.name || m.id}"
								items={[
									...memberMenu(c, { ...m, template: own?.template }),
									{ label: 'Remove from the team…', danger: true, gap: true, confirm: { title: `Remove ${m.name || m.id} from ${t.label || t.key}?`, ok: 'Remove', danger: true }, onclick: send('project-team-member-remove', { key: t.key, id: m.id }) }
								]}
							/></span>{/snippet}
						</Row>
					{:else}<Empty title="No one yet" />{/each}
				</Section>
			{/each}
			<Section title={all.teams?.length ? 'In no team' : 'Members'} foot="{standardShips(c) ? `Members without a role act as ${role(all.defaultTemplate)}, so they can change code. For someone who only asks questions, choose Operator. ` : ''}A project with no members and no team is closed to everyone but admins.">
				{#each direct as p (p.id)}
					<Row title={p.name || p.id} mono={!p.name} sub={p.templateUnknown ? does(c, p) : p.template ? role(p.template) : standard(c)}>
						{#snippet lead()}<Avatar id={p.id} name={p.name} size={36} />{/snippet}
						{#snippet meta()}{#if p.name}<span class="mono">{p.id}</span>{/if}{#if p.via}<span>{p.via}</span>{/if}{#if p.inert}<Status text="Not a member, so no access" as="warning" />{/if}{/snippet}
						{#snippet end()}<span class="flat"><Menu items={memberMenu(c, p)} label="Change {p.name || p.id}" /></span>{/snippet}
					</Row>
				{:else}<Empty title="Nobody" />{/each}
			</Section>
		{:else if pane === 'repo' && c.repositories}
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
						{#snippet meta()}{#if r.state === 'cloning'}<Status text="Cloning" as="active" />{:else if r.state === 'failed'}<Status text="Could not be cloned" />{/if}{/snippet}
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
	{#snippet under(action, c)}
		{#if action === 'project-errors-watch'}
			<DeployWorkflows {project} list={list<DeployWorkflow>(c.errorWatchWorkflows)} on={!!c.errorWatchEnabled} repos={list<{ owner: string; repo: string }>(c.githubRepos).map((r) => `${r.owner}/${r.repo}`)} {reload} />
		{/if}
	{/snippet}
	{#snippet extra(pane, c)}
		{#if pane === 'general'}
			{#if c.discordEnabled}
				<Section title="Discord channels" foot="A message in one of these starts work in this project.">
					{#snippet actions()}<ItemSheet label="Add channel" title="Add a channel" action="channel-add" extra={{ project }} asks={[{ key: 'channelId', label: 'Channel ID', mono: true }]} saved={reload} />{/snippet}
					{#each list<{ channelId: string }>(c.channels) as ch (ch.channelId)}
						<Row title={ch.channelId} mono>{#snippet end()}<Remove what="channel {ch.channelId}" action="channel-remove" body={{ channelId: ch.channelId }} saved={reload} />{/snippet}</Row>
					{:else}<Empty title="No channels" />{/each}
				</Section>
			{/if}
			<Section title="This project">
				<Row title="Spending limit" sub={Number(c.spendLimitUsd) ? `$${Number(c.spendLimitUsd)} a month` : 'None'} href={to(base, { pane: 'rules' })} />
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
			<Section title="What each role may do">
				{#each access(c).templates ?? [] as t (t.name)}<Row title={role(t.name)} sub={means(t.can)}>{#snippet meta()}<span>{t.can?.join(', ') || 'nothing'}</span>{/snippet}</Row>{/each}
			</Section>
		{:else if pane === 'repo'}
			{#if origin.data}
				<Section title="Grok Origin" foot={origin.data.detail}><Row title="Connection to the saved repository" trail={origin.data.label} /></Section>
			{/if}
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
			<Section title="Now" foot={c.storageDisabled ? 'Files are off for this project.' : c.storageInherited ? 'The same as all projects, in a folder of its own.' : c.storageBackend ? 'This project has its own.' : 'No storage is connected.'} padded>
				{const now = $derived((c.storageEffective ?? {}) as Record<string, string>)}
				{#if now.backend}<KV label="Files go to" value={now.backend === 'gdrive' ? `Google Drive folder ${now.driveFolderId}` : `gs://${[now.bucket, now.prefix].filter(Boolean).join('/')}`} mono />{/if}
				{#if now.isolation}<KV label="This project’s own folder in it" value={now.isolation} mono />{/if}
				{#if c.storageWarning}<p><Status text={String(c.storageWarning)} as="warning" /></p>{/if}
				<div class="hrow">
					{#if c.storageDisabled || c.storageSource === 'override'}<Btn confirm={{ title: c.globalStorage ? 'Use the storage of all projects?' : 'Remove this project’s storage settings?', message: `This project’s own storage settings are removed. The files stay where they are.${c.globalStorage ? '' : ' There is none for all projects, so it will have no files page.'}`, ok: c.globalStorage ? 'Use it' : 'Remove' }} done="Saved." onclick={storage('clear')}>{c.globalStorage ? 'Use the storage of all projects…' : 'Remove these settings…'}</Btn>{/if}
					{#if !c.storageDisabled}<Btn danger confirm={{ title: 'Turn off files for this project?', ok: 'Turn off', danger: true }} done="Saved." onclick={storage('disable')}>Turn off files…</Btn>{/if}
				</div>
			</Section>
		{:else if pane === 'checks'}
			<ChecksFile {project} of={checks} />
			<GitHubApp {project} app={(c.githubApp ?? {}) as Record<string, never>} owners={list<{ owner?: string }>(c.githubRepos).map((r) => r.owner ?? '').filter(Boolean)} {reload} />
		{:else if pane === 'secrets'}
			<Secrets {project} list={list<{ name: string; changedAt?: string; changedBy?: string }>(c.secrets)} {reload} />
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
			{:else}<Empty title="No environments" />{/each}
		{:else if pane === 'rules'}
			{const repos = $derived(list<{ owner: string; repo: string }>(c.githubRepos).map((r) => `${r.owner}/${r.repo}`))}
			<Section title="GitHub Actions" foot="A workflow with a rule can only be started from the branches listed.">
				{#snippet actions()}
					<ItemSheet label="Add rule" title="Add a workflow rule" action="project-actions-rule" extra={{ project }} asks={[{ key: 'repo', label: 'Repository', optional: true, options: [{ value: '', label: 'Any' }, ...repos.map((r) => ({ value: r, label: r }))] }, { key: 'workflow', label: 'Workflow file', mono: true }, { key: 'branches', label: 'Branches, one per line', lines: true, mono: true }]} saved={reload} />
				{/snippet}
				{#each list<{ repo: string; workflow: string; branches: string[] }>(c.actionsRules) as r (r.repo + r.workflow)}
					<Row title={r.workflow} mono sub="{r.repo || 'Any repository'}, {r.branches.join(', ')}">{#snippet end()}<Remove what="the rule for {r.workflow}" action="project-actions-rule-remove" body={{ project, repo: r.repo, workflow: r.workflow }} saved={reload} />{/snippet}</Row>
				{:else}<Row sub="No rules, so every workflow can be started from any branch." />{/each}
			</Section>
		{/if}
	{/snippet}
</SettingsFrame>

<style>
	/* On the page and not over it, so no glass. */
	.flat :global(.act) {
		background: none;
		-webkit-backdrop-filter: none;
		backdrop-filter: none;
		box-shadow: none;
		color: var(--sec);
	}
</style>
