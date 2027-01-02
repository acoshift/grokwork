import { plural, type Tone } from '#lib/format.ts';
import type { IconName } from '#lib/ui/icons.ts';
import type { DeployWorkflow } from '#lib/types.ts';
import { deployMissed } from '#lib/views/actions.ts';
import { modelName, quotasOf, strings } from './models';

/** Settings are described as data: which stored value fills a field, and which
 * key the server reads it back from. */
export type Conf = Record<string, unknown>;
type Values = Record<string, string | boolean>;
type Option = { value: string; label: string };

export interface FieldSpec {
	/** Key in the request body. */
	key: string;
	label: string;
	/** segment: two or three options side by side. task: one model or Auto. percent: a slider. */
	type?: 'text' | 'number' | 'percent' | 'toggle' | 'select' | 'segment' | 'area' | 'lines' | 'secret' | 'model' | 'task' | 'models';
	/** Reads the stored value. Defaults to the same key. */
	from?: (c: Conf) => unknown;
	options?: Option[];
	/** Choices that depend on the stored settings. */
	choices?: (c: Conf) => Option[];
	/** For a model: what the empty choice is called. */
	unset?: string;
	/** Starts a section of its own with this title. */
	head?: string;
	help?: string;
	/** Shown in place of help when it says something about the stored value. */
	hint?: (c: Conf) => string | undefined;
	/** For a number: what an empty field means. Without it the field can't be empty. */
	empty?: number | null;
	/** For a number: keeps two decimals, as for money. */
	decimals?: boolean;
	placeholder?: string;
	mono?: boolean;
	/** For a secret: whether one is stored, and the key that clears it. */
	isSet?: (c: Conf) => boolean;
	clear?: string;
	/** Shows the field only when this holds for the form's current values. */
	when?: (v: Values) => boolean;
	/** Milliseconds on the server, minutes on the page. */
	minutes?: boolean;
}

export interface FormSpec {
	/** For several forms with the same action. */
	id?: string;
	action: string;
	title?: string;
	fields: FieldSpec[];
	foot?: string;
	/** Shows the form only for these stored settings. */
	when?: (c: Conf) => boolean;
	/** Sent along with the fields. */
	extra?: Conf;
	/** The last word on what is sent. Throws to refuse it. */
	body?: (b: Conf) => Conf;
}

/** The current value in words, for the list of settings. */
export type Sum = string | { text: string; tone: Tone };

/** One thing to change, on a page of its own under its pane. */
export interface Screen {
	id: string;
	title: string;
	sub?: string;
	forms: FormSpec[];
}

export interface Pane {
	id: string;
	title: string;
	icon: IconName;
	/** The heading it is under in the list. */
	group?: string;
	sub?: string;
	sum?: (c: Conf) => Sum;
	forms: FormSpec[];
	/** Needs the whole window, so the list of settings is not beside it. */
	full?: boolean;
	screens?: Screen[];
}

const get = (path: string) => (c: Conf) => path.split('.').reduce<unknown>((o, k) => (o as Conf | undefined)?.[k], c);
const set = (key: string) => (c: Conf) => !!get(key)(c);
const opts = (...pairs: [string, string][]) => pairs.map(([value, label]) => ({ value, label }));
const rows = (v: unknown) => (v as unknown[] | null | undefined) ?? [];
/** Without a bot token, nothing about Discord works. */
const hasBot = (c: Conf) => !!c.discordEnabled;
const warn = (text: string): Sum => ({ text, tone: 'warning' });

const BACKUP = 'Used in this order while the model above is over its limit or its provider is down. The Tasks models come last.';
const isAuto = (v: Values) => v.model === 'auto';

export const TEMPLATES = opts(['investigator', 'Investigator'], ['operator', 'Operator'], ['builder', 'Builder'], ['approver', 'Approver'], ['admin', 'Project admin']);
export const DEPLOY_CAPS = opts(['', 'Anyone who can ship'], ['approve', 'Approvers'], ['adminProject', 'Project admins'], ['merge', 'People who can merge'], ['safeOps', 'Operators']);

/** The project's roles, its own ones too. */
export const roles = (c: Conf) => {
	const access = c.access as { templates?: { name: string }[] } | undefined;
	return (access?.templates ?? []).map((t) => ({ value: t.name, label: TEMPLATES.find((x) => x.value === t.name)?.label ?? t.name }));
};
const env = (key: string) => (c: Conf) => (c[key] ? `Without a stored one, ${c[key]} on the server is used.` : undefined);

const KINDS = opts(['', 'Not set'], ['gcs', 'Google Cloud Storage'], ['gdrive', 'Google Drive']);
const kind = (v: unknown) => KINDS.find((k) => k.value === v)?.label ?? 'Not set';
const storage = (from: (k: string) => string): FieldSpec[] => [
	{ key: 'backend', label: 'Kind', type: 'select', from: get(from('backend')), options: KINDS },
	{ key: 'gcsBucket', label: 'Bucket', from: get(from('bucket')), mono: true, when: (v) => v.backend !== 'gdrive' },
	{ key: 'prefix', label: 'Folder in the bucket', from: get(from('prefix')), mono: true, when: (v) => v.backend !== 'gdrive' },
	{ key: 'driveFolderId', label: 'Drive folder ID or address', from: get(from('folderId')), mono: true, when: (v) => v.backend === 'gdrive' },
	{ key: 'credentialsFile', label: 'Credentials file', from: get(from('credentialsFile')), mono: true, help: 'Path on the server. Google Drive needs one, unless the storage of all projects has it. Empty uses the server’s own login for a bucket.' }
];
const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

const TASK: FormSpec = {
	id: 'tasks',
	action: 'agent',
	// The fields for Auto are hidden while it is off, and then stay as stored.
	body: (b) => (b.model === 'auto' ? b : { model: b.model }),
	fields: [
		{ key: 'model', label: 'Model', type: 'task' },
		{ key: 'autoStandard', head: 'Standard tasks', label: 'Standard tasks', type: 'models', unset: 'Add at least one model', from: get('autoModel.standard'), when: isAuto, help: 'Required. The first one whose plan has room is used. Work that Auto doesn’t judge, such as reviews with no model of their own, uses the first one.' },
		{ key: 'autoLight', head: 'Light tasks', label: 'Light tasks', type: 'models', unset: 'Same as standard tasks', from: get('autoModel.light'), when: isAuto, help: 'Questions and small, obvious changes.' },
		{ key: 'autoHard', head: 'Hard tasks', label: 'Hard tasks', type: 'models', unset: 'Same as standard tasks', from: get('autoModel.hard'), when: isAuto, help: 'Unclear causes, design, security, races, data migrations.' },
		{ key: 'autoClassifierModel', head: 'How Auto decides', label: 'Model that judges the task', type: 'model', unset: 'Same as Session titles', from: get('autoModel.classifierModel'), when: isAuto, help: 'A small, fast one is enough. Session titles, then the first standard model, are its backups. If none answers, the task counts as standard.' },
		{ key: 'autoMaxUsedPercent', label: 'Pass over a plan that is', type: 'percent', from: get('autoModel.maxUsedPercent'), when: isAuto, help: 'If every plan is fuller, the one with the most left is used. Auto never goes past 100%, even if the plan can go on for extra money. It uses a Gemini model only while its program reports plan limits.' }
	]
};
const job = (id: string, title: string, sub: string, key: string, unset: string, backup?: { key: string; help: string }, more: FieldSpec[] = [], hint?: FieldSpec['hint']): Screen => ({
	id,
	title,
	sub,
	forms: [
		{
			id,
			action: 'agent',
			fields: [
				{ key, label: 'Model', type: 'model', unset, hint },
				...(backup ? [{ key: backup.key, head: 'Backups', label: 'Backups', type: 'models', unset: 'None', help: backup.help } satisfies FieldSpec] : []),
				...more
			]
		}
	]
});

export const JOBS: Screen[] = [
	{ id: 'tasks', title: 'Tasks', sub: 'What new sessions run on, unless a person picks another model. A session keeps the model it began with.', forms: [TASK] },
	job('quick', 'Quick reviews', 'Looks at every pull request in projects that turn quick reviews on. Choose a small, cheap model: it runs again on each new commit.', 'quickReviewModel', 'Off', {
		key: 'quickReviewBackupModels',
		help: 'Used in this order while the model above is over its limit or its provider is down. The Tasks models are never used.'
	}),
	job('deep', 'Deep reviews', 'Reviews that a person starts, for code that must not go wrong. Choose a strong model with high effort.', 'reviewModel', 'Same as Tasks', { key: 'reviewBackupModels', help: BACKUP }),
	job('ask', 'Questions on a pull request', 'Answers on the page of a pull request.', 'askModel', 'Same as Deep reviews', { key: 'askBackupModels', help: `${BACKUP} The review models come before those.` }),
	job(
		'agent',
		'Project agent',
		'The chat that each person has with a project. A change here moves every chat on its next message.',
		'projectAgentModel',
		'Same as Tasks',
		undefined,
		[
			{
				key: 'projectAgentCompactTokens',
				label: 'Summarize a chat',
				type: 'select',
				options: opts(['0', 'When it is almost full'], ['100000', 'At about 100,000 tokens'], ['200000', 'At about 200,000 tokens'], ['300000', 'At about 300,000 tokens'], ['500000', 'At about 500,000 tokens']),
				help: 'The agent reads the whole chat again for every message, so a long one uses more of the plan. At this size a summary replaces the older messages, and the agent can forget details. The page still shows them all. For chats on Claude only.'
			}
		],
		(c) => (String(c.projectAgentRuns ?? '').startsWith('grok') ? 'Chats run on Grok now. Grok can’t attach one tool server alone, so a chat also reaches every server in the server’s Grok login. A Claude model keeps chats to Grok Work’s own tools.' : undefined)
	),
	job('titles', 'Session titles', 'A few words for each new session. A small model is enough.', 'summarizeModel', 'Same as Tasks', { key: 'summarizeBackupModels', help: BACKUP })
];

const PROGRAMS: Screen = {
	id: 'programs',
	title: 'Programs',
	sub: 'Where the Grok, Claude, and Gemini programs are on this server.',
	forms: [
		{
			id: 'programs',
			action: 'agent',
			fields: [
				{ key: 'grokBin', label: 'Grok program', mono: true },
				{ key: 'claudeBin', label: 'Claude program', mono: true },
				{ key: 'agyBin', label: 'Gemini program', mono: true, help: 'The Antigravity CLI, agy. It uses the account and plan it is signed in to on this server, and everyone here shares them.' }
			]
		}
	]
};

export const GLOBAL: Pane[] = [
	{
		id: 'models',
		title: 'Agent and models',
		icon: 'agent',
		group: 'Agents',
		full: true,
		forms: [],
		screens: [...JOBS, PROGRAMS, ...['Claude', 'Grok', 'Gemini'].map((a) => ({ id: a.toLowerCase(), title: a, sub: 'Tap to turn an effort on or off. People can choose the ones with a tick.', forms: [] }))],
		sum: (c) => {
			const full = quotasOf(c).filter((q) => q.blocked && !q.projects.length).map((q) => q.agent);
			if (!c.model) return { text: 'No model for tasks, so nothing can start', tone: 'bad' };
			return `${c.model === 'auto' ? 'Auto' : modelName(String(c.model))} for tasks${full.length ? `, ${full.join(' and ')} ${full.length === 1 ? 'is' : 'are'} full` : ''}`;
		}
	},
	{
		id: 'prices',
		title: 'Model prices',
		icon: 'spend',
		group: 'Agents',
		sub: 'In dollars for a million tokens. Without one, Spend shows “at least”.',
		sum: (c) => {
			const n = rows(c.modelRateItems).filter((r) => !(r as { Configured?: boolean }).Configured).length;
			return n ? warn(`${plural(n, 'model')} ${n === 1 ? 'has' : 'have'} no price`) : 'Every model has one';
		},
		forms: []
	},
	{
		id: 'general',
		title: 'General',
		icon: 'config',
		group: 'Agents',
		sum: () => 'Runs, restarts, notifications',
		forms: [
			{
				action: 'run',
				title: 'Runs',
				fields: [
					{ key: 'maxTurns', label: 'Turns in one run', type: 'number' },
					{ key: 'timeoutMs', label: 'Time limit in minutes', type: 'number', minutes: true },
					{ key: 'maxConcurrentRuns', label: 'Runs at once', type: 'number', empty: 0, placeholder: 'No limit' },
					{ key: 'maxConcurrentRunsUser', label: 'Runs at once for each person', type: 'number', empty: 0, placeholder: 'No limit' }
				]
			},
			{ action: 'resume', title: 'Restarts', fields: [{ key: 'enabled', label: 'Go on with runs that a restart cut off', type: 'toggle', from: get('resumeActiveRuns') }] },
			{
				action: 'notify',
				title: 'Notifications',
				fields: [
					{ key: 'notifyOnDone', label: 'Tell people when a run ends', type: 'select', options: opts(['never', 'Never'], ['errors', 'Only when it fails'], ['long_only', 'Only after a long run'], ['always', 'Always']) },
					{ key: 'notifyOnDoneLongMs', label: 'A long run takes more minutes than', type: 'number', minutes: true, when: (v) => v.notifyOnDone === 'long_only' }
				]
			}
		]
	},
	{ id: 'skills', title: 'Skills', icon: 'bolt', group: 'Agents', sub: 'Type / in a message to use one', forms: [] },
	{
		id: 'ci',
		title: 'CI and safety',
		icon: 'reviews',
		group: 'Shipping',
		sum: (c) => [c.autoFixCI ? `Fixes failing checks, ${plural(Number(c.autoFixCIMax ?? 0), 'try', 'tries')}` : 'Failing checks are left alone', get('checks.paused')(c) ? 'checks are paused' : ''].filter(Boolean).join(', '),
		forms: [
			{
				action: 'ci',
				title: 'Failing checks',
				fields: [
					{ key: 'autoFixCI', label: 'Start a fix when checks fail', type: 'toggle' },
					{ key: 'autoFixCIMax', label: 'Tries for each session', type: 'number', when: (v) => !!v.autoFixCI }
				]
			},
			{
				action: 'checks',
				title: 'Checks on this server',
				foot: 'For the projects that run their checks here. They run with low priority, so other work goes first.',
				fields: [
					{ key: 'paused', label: 'Pause checks', type: 'toggle', from: get('checks.paused'), help: 'What runs now goes on' },
					{ key: 'maxParallel', label: 'Checks at once', type: 'number', from: get('checks.maxParallel') },
					{ key: 'cpus', label: 'Processor cores for all of them', type: 'number', from: get('checks.cpus'), help: 'Go builds keep to it. Other tools can read their share from GW_CPUS.' },
					{ key: 'cacheMaxGB', label: 'Largest build cache in GB', type: 'number', from: get('checks.cacheMaxGB') },
					{ key: 'minFreeGB', label: 'Start none below this much free disk space in GB', type: 'number', from: get('checks.minFreeGB') }
				]
			},
			{
				action: 'risky',
				title: 'Risky paths',
				fields: [
					{ key: 'useDefault', label: 'Use the standard list', type: 'toggle', from: get('riskyPathUseDefault'), help: 'Changes to these files are pointed out when a run ends' },
					{ key: 'globs', label: 'Paths, one per line', type: 'area', mono: true, from: get('riskyPathGlobs'), when: (v) => !v.useDefault, help: '* and ** work. A line that starts with # is a note. An empty list points out nothing.' }
				]
			}
		]
	},
	{
		id: 'deploys',
		title: 'Deploys',
		icon: 'deploys',
		group: 'Shipping',
		sum: (c) => [c.maxConcurrentDeploys ? `${c.maxConcurrentDeploys} at once` : '', strings(c.deployPath).length ? `programs from ${plural(strings(c.deployPath).length, 'extra folder')}` : ''].filter(Boolean).join(', ').replace(/^p/, 'P') || 'No extra programs',
		forms: [
			{
				action: 'deploys',
				title: 'Programs for deploys',
				foot: 'For the deploys of every project, from the next one on. Agents and checks don’t use them.',
				fields: [
					{ key: 'path', label: 'Folders with extra programs, one per line', type: 'lines', mono: true, from: get('deployPath'), placeholder: '/Users/me/google-cloud-sdk/bin', help: 'Full paths on the server, for programs such as gcloud that are not found elsewhere. A PATH variable in an environment’s settings replaces this.' }
				]
			}
		]
	},
	{
		id: 'worktrees',
		title: 'Worktrees',
		icon: 'worktrees',
		group: 'Shipping',
		sum: (c) => (c.worktreeIdleTTLDays ? `Removed after ${plural(Number(c.worktreeIdleTTLDays), 'day')}` : 'Kept until the work is merged'),
		forms: [
			{
				action: 'worktrees',
				title: 'Cleaning up',
				fields: [
					{ key: 'worktreeIdleTTLDays', label: 'Days before an idle worktree is removed', type: 'number', help: '0 keeps them.' },
					{ key: 'terminalSessionTTLDays', label: 'Days before a finished session is removed', type: 'number', help: '0 keeps them. Its uploaded files go too. The record of its turns stays.' },
					{ key: 'worktreeDir', label: 'Folder', mono: true, hint: (c) => `Path on the server. Empty uses the data folder. New worktrees go in ${c.worktreesRoot}.` }
				]
			}
		]
	},
	{
		id: 'discord',
		title: 'Discord',
		icon: 'sessions',
		group: 'Connections',
		sum: (c) => {
			if (!hasBot(c)) return 'Off';
			const n = plural(rows(c.channels).length, 'channel');
			return c.discordConnected === false ? warn('Not connected') : c.discordConnected ? `Connected, ${n}` : n;
		},
		forms: [
			{ action: 'guild', title: 'Server', when: hasBot, fields: [{ key: 'discordGuildId', label: 'Discord server ID', from: get('discordGuildID'), mono: true, help: 'For projects that don’t set their own.' }] },
			{ action: 'pr-links', title: 'Pull request links', when: hasBot, fields: [{ key: 'discordPRLink', label: 'Links in Discord open', type: 'segment', options: opts(['github', 'GitHub'], ['web', 'Grok Work']), hint: (c) => (c.webPublicBaseURL ? `Links here start with ${c.webPublicBaseURL}.` : 'Links open GitHub until webPublicBaseURL is set in config.json.') }] },
			{
				action: 'board',
				title: 'Activity board',
				when: hasBot,
				foot: 'What @Grok /board shows in Discord.',
				fields: [
					{ key: 'boardStaleDays', label: 'Days before work counts as stale', type: 'number' },
					{ key: 'boardDigestChannel', label: 'Channel ID for the daily digest', mono: true, help: 'Empty sends no digest.' }
				]
			}
		]
	},
	{
		id: 'storage',
		title: 'Storage',
		icon: 'folder',
		group: 'Connections',
		sum: (c) => (get('storage.configured')(c) ? kind(get('storage.backend')(c)) : 'Not set'),
		forms: [
			{
				action: 'storage',
				title: 'Files',
				foot: 'Projects use this, each in its own folder, unless they set their own.',
				fields: storage((k) => 'storage.' + k),
				// Without a kind the server guesses one from what is left in the other fields.
				body: (b) => (b.backend ? b : { backend: '', gcsBucket: '', prefix: '', driveFolderId: '', credentialsFile: '' })
			}
		]
	},
	{
		id: 'access',
		title: 'API and MCP',
		icon: 'code',
		group: 'Connections',
		sum: (c) => [`User MCP is ${c.userMCPEnabled ? 'on' : 'off'}`, c.userAPIEnabled ? 'user API is on' : ''].filter(Boolean).join(', '),
		forms: [
			{ action: 'user-mcp', title: 'People’s own agents', fields: [{ key: 'enabled', label: 'User MCP', type: 'toggle', from: get('userMCPEnabled'), help: 'Lets an agent of a person act as that person' }] },
			{ action: 'user-api', title: 'Other clients', fields: [{ key: 'enabled', label: 'User API', type: 'toggle', from: get('userAPIEnabled'), help: 'For the old iOS app, which is no longer developed, and other clients. This web app does not need it.' }] },
			{
				action: 'apns',
				title: 'Notifications of the old iOS app',
				foot: 'The app is no longer developed. This needs a paid Apple Developer account.',
				fields: [
					{ key: 'enabled', label: 'Send push notifications', type: 'toggle', from: get('apns.enabled') },
					{ key: 'teamId', label: 'Team ID', from: get('apns.teamId'), mono: true },
					{ key: 'keyId', label: 'Key ID', from: get('apns.keyId'), mono: true },
					{ key: 'bundleId', label: 'Bundle ID', from: get('apns.bundleId'), mono: true },
					{ key: 'keyFile', label: 'Key file', type: 'secret', isSet: set('apns.keyFileSet'), mono: true, help: 'Path on the server.' },
					{ key: 'sandbox', label: 'Use Apple’s sandbox', type: 'toggle', from: get('apns.sandbox') }
				]
			}
		]
	},
	{ id: 'projects', title: 'Projects', icon: 'projects', forms: [] }
];

const quick = (c: Conf) => (c.quickReviewModel ? modelName(String(c.quickReviewModel)) : '');
const limit = (c: Conf) => (Number(c.spendLimitUsd) ? `$${Number(c.spendLimitUsd)} a month` : '');

export const PROJECT: Pane[] = [
	{
		id: 'general',
		title: 'General',
		icon: 'config',
		sum: (c) => `${c.disabled ? 'Background work is off' : 'Active'}${!hasBot(c) ? '' : c.discordChannelID || rows(c.channels).length ? ', Discord channel is set' : ', no Discord channel'}`,
		forms: [
			{
				action: 'project-mode',
				title: 'New sessions',
				fields: [{ key: 'defaultMode', label: 'Start in', type: 'select', options: opts(['', 'Standard'], ['fix', 'Fix'], ['investigate', 'Investigate'], ['explain', 'Explain'], ['case', 'Case']) }]
			},
			{ action: 'project-case-key', title: 'Cases', fields: [{ key: 'caseKey', label: 'First part of a case’s key', mono: true, placeholder: 'From the project’s name', help: 'Up to 10 letters and digits, starting with a letter. Cases already filed keep their keys.' }] },
			{ action: 'project-disabled', title: 'Background work', fields: [{ key: 'disabled', label: 'Stop background fetches and pull request updates', type: 'toggle', help: 'For a project that is not in use. Sessions, deploys, and fetching by hand still work.' }] },
			{
				action: 'project-discord',
				title: 'Discord',
				when: hasBot,
				fields: [
					{ key: 'channelId', label: 'Channel for new threads', type: 'select', from: get('discordChannelID'), choices: (c) => [{ value: '', label: 'Automatic' }, ...((c.channels as { channelId: string }[] | null) ?? []).map((x) => ({ value: x.channelId, label: x.channelId }))] },
					{ key: 'guildId', label: 'Server ID', from: get('discordGuildID'), mono: true, placeholder: 'Same as for all projects' }
				]
			}
		]
	},
	{
		id: 'people',
		title: 'People',
		icon: 'account',
		sum: (c) => {
			const a = (c.access ?? {}) as { members?: { id: string; inert?: boolean }[]; teams?: { people?: { id: string }[] }[] };
			const n = new Set([...(a.members ?? []).filter((m) => !m.inert), ...(a.teams ?? []).flatMap((t) => t.people ?? [])].map((m) => m.id)).size;
			if (!n) return warn('Nobody but admins');
			return `${plural(n, 'person', 'people')}${a.teams?.length ? ` in ${plural(a.teams.length, 'team')}` : ''}`;
		},
		forms: [
			{
				action: 'project-safe-team',
				title: 'Members with no role',
				fields: [
					{ key: 'safeTeamMode', label: 'Limit members who have no role', type: 'toggle', help: 'With this off, they can ship' },
					{ key: 'safeTeamDefaultTemplate', label: 'They act as', type: 'select', choices: roles, when: (v) => !!v.safeTeamMode }
				]
			}
		]
	},
	{
		id: 'repo',
		title: 'Repository',
		icon: 'worktrees',
		sum: (c) => {
			const r = rows(c.githubRepos) as { owner: string; repo: string }[];
			const own = rows(c.repositories).length;
			const what = r.length === 1 ? `${r[0].owner}/${r[0].repo}` : plural(r.length || own, 'repository', 'repositories');
			return (r.length || own ? what : 'From the project’s folder') + (c.primaryBranch ? `, into ${c.primaryBranch}` : '');
		},
		forms: [
			{
				action: 'project-github',
				title: 'GitHub',
				fields: [{ key: 'repos', label: 'Repositories, one per line', type: 'lines', mono: true, placeholder: 'owner/name', help: 'Empty uses the GitHub repository of the project’s folder, or of each repository directly inside it.', from: (c) => ((c.githubRepos as { owner: string; repo: string }[] | null) ?? []).map((r) => `${r.owner}/${r.repo}`) }]
			},
			{ action: 'project-primary-branch', title: 'Main branch', fields: [{ key: 'primaryBranch', label: 'Branch', mono: true, placeholder: 'Found from the repository', help: 'New worktrees, commits, and deploys start from it. Every repository in the project needs a branch with this name.', hint: (c) => (c.primaryBranchInvalid ? 'The stored name is not valid, so it is ignored.' : undefined) }] },
			{
				action: 'project-cherry-pick-targets',
				title: 'Release branches',
				fields: [
					{ key: 'targets', label: 'Branches, one per line', type: 'lines', mono: true, from: get('cherryPickTargetsText'), hint: (c) => (c.cherryPickTargetsInvalid ? 'One or more of these names are not valid, so they are ignored.' : 'Up to 8. The main branch can’t be one.') },
					{ key: 'forcePush', label: 'Move the branch to a commit instead of cherry-picking', type: 'toggle', from: get('forcePushTargets'), help: 'This can drop commits that are only on the branch' }
				]
			},
			{
				action: 'project-repo-worktrees',
				title: 'Several repositories',
				when: (c) => c.repoFolder === true,
				fields: [{ key: 'enabled', label: 'Give sessions their own worktrees', type: 'toggle', from: get('repoWorktrees'), help: 'Each session gets one in every repository it changes. Without it, sessions share this folder. Members can then also read the files in it that are in no repository. A session that is already open starts a new conversation.' }]
			},
			{
				action: 'project-fetch',
				title: 'Fetching',
				fields: [
					{ key: 'repoFetchIntervalMinutes', label: 'Minutes between fetches, at least', type: 'number', help: '0 turns background fetches off.' },
					{ key: 'preferGrokOrigin', label: 'Fetch from Grok Origin first', type: 'toggle', help: 'Does nothing until its repository is set. Commits, new worktrees, and deploys then show what that mirror has.' },
					{ key: 'grokOriginRepo', label: 'Grok Origin repository', mono: true, placeholder: 'owner/name', help: 'Also used when GitHub limits fetches. Empty never reads Grok Origin.' }
				]
			}
		]
	},
	{
		id: 'rules',
		title: 'Workflow rules',
		icon: 'play',
		group: 'How work ships',
		sum: (c) => [c.directToPrimary ? 'Straight to the main branch' : 'Pull requests', c.quickReview ? 'quick review is on' : '', limit(c)].filter(Boolean).join(', '),
		forms: [
			{
				action: 'project-ship',
				title: 'Shipping',
				fields: [{ key: 'directToPrimary', label: 'Finished work goes', type: 'segment', from: (c) => (c.directToPrimary ? 'direct' : ''), options: opts(['', 'Pull request'], ['direct', 'Straight to main']) }],
				body: (b) => ({ ...b, directToPrimary: b.directToPrimary === 'direct' })
			},
			{ action: 'project-merge', fields: [{ key: 'retestBeforeMerge', label: 'Test again before each merge', type: 'toggle', help: 'Each one is first brought up to date with its branch, and its checks run again. Slower, but safer when many merge.' }] },
			{
				action: 'project-quick-review',
				title: 'Reviews',
				foot: 'A quick review reads the changes again on each new commit, and says if a person has to read them. It is information here only: it is not posted on GitHub and blocks nothing.',
				fields: [
					{ key: 'enabled', label: 'Quick review of every pull request', type: 'toggle', from: get('quickReview'), hint: (c) => (c.quickReviewModelSet ? quick(c) : 'First choose a model for quick reviews in the settings for all projects, under Agent and models.') },
					{ key: 'sensitivePaths', label: 'Paths that a person must read', type: 'lines', mono: true, from: get('sensitivePaths'), placeholder: 'internal/billing/**', help: 'One per line. * and ** work. Sign-in, money, database, and deploy files count without being listed.' }
				]
			},
			{
				action: 'project-spend-limit',
				title: 'Spending',
				foot: 'For everything agents do in this project. Runs on a model with no price can’t be counted. Admins are told at 80% and at 100%.',
				fields: [
					{ key: 'monthlyUsd', label: 'Limit for a month ($)', type: 'number', empty: null, decimals: true, from: get('spendLimitUsd'), placeholder: 'No limit', hint: (c) => (c.spentNow ? `${c.spentNow}. A month starts on the 1st, UTC time.` : 'A month starts on the 1st, UTC time.') },
					{ key: 'atLimit', label: 'At the limit', type: 'segment', from: get('spendLimitAction'), options: opts(['warn', 'Only warn'], ['stop', 'Stop new work']), when: (v) => !!String(v.monthlyUsd).trim(), help: 'Stop refuses new sessions, messages to agents, reviews, and automatic work. What already runs goes on, so the total can end a little over.' }
				]
			},
			{ action: 'project-memory', title: 'Memory', fields: [{ key: 'enabled', label: 'Agents read and write notes', type: 'toggle', from: get('memoryEnabled'), help: 'Turning this off keeps the notes but hides them from agents' }] }
		]
	},
	{
		id: 'checks',
		title: 'Checks',
		icon: 'check',
		group: 'How work ships',
		sum: (c) => (!c.checksEnabled ? 'Off' : c.checksReport ? 'On, told to GitHub' : 'On, shown only here'),
		forms: [
			{
				action: 'project-checks',
				title: 'Pull requests',
				foot: 'Checks run the code of a pull request on this server with Grok Work’s own user, so turn them on only where you trust everyone who can push. Pull requests from forks never run.',
				fields: [
					{ key: 'enabled', label: 'Run checks for pull requests', type: 'toggle', from: get('checksEnabled'), help: 'The checks below, for each new commit' },
					{ key: 'report', label: 'Report results to GitHub', type: 'toggle', from: get('checksReport'), when: (v) => !!v.enabled, help: 'Merging here then waits for them. To block merging on GitHub too, require the status “grokwork” in the branch’s protection rules. Without this, results show only here and block nothing.' }
				]
			}
		]
	},
	{
		id: 'deploys',
		title: 'Deploys',
		icon: 'deploys',
		group: 'How work ships',
		sum: (c) => {
			const envs = rows(c.deployEnvs) as { name: string; requireCapability?: string }[];
			if (!(c.features as { deploy?: boolean } | undefined)?.deploy) return 'Off on this server';
			if (!c.deployEnabled) return 'Off';
			const gated = envs.find((e) => e.requireCapability === 'approve');
			return gated ? `${capital(gated.name)} needs an approver` : envs.length ? plural(envs.length, 'environment') : 'No environments';
		},
		forms: [{ action: 'project-deploy-enabled', fields: [{ key: 'enabled', label: 'Allow deploys', type: 'toggle', from: get('deployEnabled') }] }]
	},
	{ id: 'secrets', title: 'Secrets', icon: 'lock', group: 'How work ships', sum: (c) => (rows(c.secrets).length ? `${rows(c.secrets).length} for tests` : 'None'), forms: [] },
	{
		id: 'integrations',
		title: 'Integrations',
		icon: 'linear',
		group: 'Connections',
		sum: (c) => [c.linearEnabled && 'Linear', c.clickUpEnabled && 'ClickUp', c.figmaEnabled && 'Figma', c.claudeTokenSet && 'own Claude account'].filter(Boolean).join(', ').replace(/^own/, 'Own') || 'None',
		forms: [
			{
				action: 'project-linear',
				title: 'Linear',
				fields: [
					{ key: 'enabled', label: 'Use Linear', type: 'toggle', from: get('linearEnabled') },
					{ key: 'teamKey', label: 'Team key', from: get('linearTeamKey'), mono: true },
					{ key: 'apiKey', label: 'API key', type: 'secret', isSet: set('linearAPIKeySet'), clear: 'clearApiKey', hint: env('linearEnvHint') }
				]
			},
			{
				action: 'project-clickup',
				title: 'ClickUp',
				fields: [
					{ key: 'enabled', label: 'Use ClickUp', type: 'toggle', from: get('clickUpEnabled') },
					{ key: 'workspaceId', label: 'Workspace ID', from: get('clickUpWorkspaceId'), mono: true },
					{ key: 'listId', label: 'List ID', from: get('clickUpListId'), mono: true },
					{ key: 'customIdPrefix', label: 'Custom ID prefix', from: get('clickUpCustomIdPrefix'), mono: true },
					{ key: 'apiKey', label: 'API key', type: 'secret', isSet: set('clickUpAPIKeySet'), clear: 'clearApiKey', hint: env('clickUpEnvHint') }
				]
			},
			{
				action: 'project-figma',
				title: 'Figma',
				fields: [
					{ key: 'enabled', label: 'Use Figma', type: 'toggle', from: get('figmaEnabled') },
					{ key: 'accountLabel', label: 'Account', from: get('figmaAccountLabel') },
					{ key: 'apiKey', label: 'API key', type: 'secret', isSet: set('figmaAPIKeySet'), clear: 'clearApiKey', hint: env('figmaEnvHint') }
				]
			},
			{
				action: 'project-claude',
				title: 'Claude account',
				foot: 'Claude runs in this project use this account. Without a token they use the one signed in on the server.',
				fields: [{ key: 'token', label: 'Token', type: 'secret', isSet: set('claudeTokenSet'), clear: 'clearToken', help: 'Sign in to the account and run “claude setup-token”. The token lasts one year.' }]
			},
			{
				action: 'project-agent-mcp',
				title: 'Tools while investigating',
				foot: 'Grok can’t allow one tool server alone. This also gives it every server in the server’s Grok settings, so turn it on for trusted teams only. It has no effect for people whose role has no commands on this server, such as Operators.',
				fields: [{ key: 'enabled', label: 'Give Grok its tools when it only investigates', type: 'toggle', from: get('agentMCPAlways') }]
			}
		]
	},
	{
		id: 'errors',
		title: 'Error sources',
		icon: 'warn',
		group: 'Connections',
		sum: (c) => {
			if (c.errorWatchStopped) return warn('The watch was turned off');
			if (c.errorWatchEnabled && (rows(c.errorWatchWorkflows) as DeployWorkflow[]).some(deployMissed)) return warn('Deploys are not seen');
			const on = [c.gcpErrorsEnabled && 'Google Cloud', c.sentryEnabled && 'Sentry', c.deploysErrorsEnabled && 'deploys.app'].filter(Boolean).join(', ');
			return on ? `${on}, watch is ${c.errorWatchEnabled ? 'on' : 'off'}` : 'None';
		},
		forms: [
			{
				action: 'project-errors-watch',
				title: 'Error watch',
				foot: 'Looks for new errors every 10 minutes, and more often for an hour after a deploy. Each new one gets an investigation that only reads. The cause goes to your inbox, and to the people whose pull requests were in the deploy before it. Errors that are there already are not new.',
				fields: [
					{
						key: 'enabled',
						label: 'Investigate new errors',
						type: 'toggle',
						from: get('errorWatchEnabled'),
						help: 'Runs with the access of the person who saved this last',
						hint: (c) => (c.errorWatchStopped ? `Turned off by Grok Work: ${c.errorWatchStopped}.` : c.errorWatchOwner ? `Runs with the access of ${c.errorWatchOwner}, until another person saves this` : undefined)
					},
					{ key: 'dailyLimit', label: 'Investigations in 24 hours, at most', type: 'number', from: get('errorWatchLimit') }
				]
			},
			{
				action: 'project-errors-gcp',
				title: 'Google Cloud',
				fields: [
					{ key: 'enabled', label: 'Read errors from Google Cloud', type: 'toggle', from: get('gcpErrorsEnabled') },
					{ key: 'projectId', label: 'Project ID', from: get('gcpProjectId'), mono: true },
					{ key: 'projectNumber', label: 'Project number', from: get('gcpProjectNumber'), mono: true },
					{ key: 'service', label: 'Service', from: get('gcpService'), mono: true, placeholder: 'All services' },
					{ key: 'credentialsFile', label: 'Credentials file', from: get('gcpCredentialsFile'), mono: true, help: 'Path on the server.' }
				]
			},
			{
				action: 'project-errors-sentry',
				title: 'Sentry',
				fields: [
					{ key: 'enabled', label: 'Read errors from Sentry', type: 'toggle', from: get('sentryEnabled') },
					{ key: 'org', label: 'Organization', from: get('sentryOrg'), mono: true },
					{ key: 'sentryProject', label: 'Project', mono: true },
					{ key: 'baseURL', label: 'Address', from: get('sentryBaseURL'), mono: true, placeholder: 'https://sentry.io' },
					{ key: 'authToken', label: 'Auth token', type: 'secret', isSet: set('sentryAuthTokenSet'), clear: 'clearToken', hint: env('sentryEnvHint') }
				]
			},
			{
				action: 'project-errors-deploys',
				title: 'deploys.app',
				fields: [
					{ key: 'enabled', label: 'Read errors from deploys.app', type: 'toggle', from: get('deploysErrorsEnabled') },
					{ key: 'deploysProject', label: 'Project', from: get('deploysErrorsProject'), mono: true },
					{ key: 'location', label: 'Location', from: get('deploysErrorsLocation'), mono: true },
					{ key: 'deployment', label: 'Deployment', from: get('deploysErrorsDeployment'), mono: true },
					{ key: 'apiToken', label: 'API token', type: 'secret', isSet: set('deploysAPITokenSet'), clear: 'clearToken', hint: env('deploysEnvHint') }
				]
			}
		]
	},
	{
		id: 'storage',
		title: 'Storage',
		icon: 'folder',
		group: 'Connections',
		sum: (c) => (c.storageDisabled ? 'Off' : c.storageInherited ? 'Same as all projects' : kind(c.storageBackend)),
		forms: [
			{
				action: 'project-storage',
				title: 'Storage of its own',
				extra: { action: 'save' },
				body: (b) => {
					if (!b.backend) throw new Error('Choose a kind. To drop this project’s own storage, use the buttons below.');
					return b;
				},
				fields: storage((k) => 'storage' + capital(k === 'folderId' ? 'driveFolderId' : k))
			}
		]
	},
	{
		id: 'sla',
		title: 'Case deadlines',
		icon: 'today',
		group: 'Connections',
		sub: 'In minutes. An empty field sets no deadline.',
		sum: (c) => {
			const all = slaRows(c);
			const n = all.filter((r) => r.firstResponse || r.resolution).length;
			return n ? `Set for ${n} of ${all.length} levels` : 'Not set';
		},
		forms: []
	}
];

const slaRows = (c: Conf) => rows(c.sla) as { severity: string; firstResponse: string; resolution: string }[];

/** The case levels come from the server, so their form is made from what is stored. */
export function slaForm(c: Conf): FormSpec {
	const all = slaRows(c);
	return {
		action: 'project-sla',
		fields: all.flatMap((r, i): FieldSpec[] => [
			{ key: `${r.severity}|first`, head: capital(r.severity), label: 'First answer', placeholder: 'No deadline', from: () => all[i].firstResponse },
			{ key: `${r.severity}|solved`, label: 'Solved', placeholder: 'No deadline', from: () => all[i].resolution }
		]),
		body: (b) => {
			const minutes = (v: unknown) => {
				if (!v) return undefined;
				if (!/^\d+$/.test(String(v))) throw new Error('Deadlines are whole minutes.');
				return Number(v);
			};
			const sla = Object.fromEntries(
				all.map((r) => [r.severity, Object.fromEntries([['firstResponseMinutes', minutes(b[`${r.severity}|first`])], ['resolutionMinutes', minutes(b[`${r.severity}|solved`])]].filter(([, v]) => v !== undefined))])
			);
			return { project: b.project, sla };
		}
	};
}

