import { me } from './me.svelte';
import type { ProjectOverview } from './types';
import type { IconName } from './ui/icons';

export interface ProjectPage {
	suffix: string;
	icon: IconName;
	label: string;
	/** The list of the project's page that it is in. */
	group?: 'code';
	/** A short note beside the name, such as how many are open. */
	count?: string;
}

const some = (n: number | undefined, word = '') => (n ? [n, word].filter(Boolean).join(' ') : undefined);

/** The pages a project has. An integration that is off has none. Until the
 * overview arrives, only the ones every project has are listed. */
export function projectNav(project: string, o: ProjectOverview | undefined): ProjectPage[] {
	const pages: (ProjectPage | false | undefined)[] = [
		{ suffix: '', icon: 'projects', label: 'Overview' },
		me.canAgent && { suffix: '/agent', icon: 'agent', label: 'Agent' },
		{ suffix: '/sessions', icon: 'sessions', label: 'Sessions' },
		{ suffix: '/schedules', icon: 'clock', label: 'Schedules', count: some(o?.schedulesActive) },
		{ suffix: '/cases', icon: 'cases', label: 'Cases', count: some(o?.casesOpen) },
		{ suffix: '/ship', icon: 'ship', label: 'Ship', count: some(o?.openPRs) },
		{ suffix: '/issues', icon: 'issue', label: 'Issues', count: o?.openIssues && o.openIssuesAtLeast ? `at least ${o.openIssues}` : some(o?.openIssues) },
		o?.linearEnabled && { suffix: '/linear', icon: 'linear', label: 'Linear' },
		o?.clickUpEnabled && { suffix: '/clickup', icon: 'list', label: 'ClickUp' },
		!!o?.errorSources?.length && { suffix: '/errors', icon: 'warn', label: 'Errors', count: some(o?.newErrors, 'new') },
		{ suffix: '/commits', icon: 'history', label: 'Commits', group: 'code' },
		{ suffix: '/code', icon: 'code', label: 'Code', group: 'code' },
		o?.storageEnabled && { suffix: '/files', icon: 'folder', label: 'Files', group: 'code' },
		o?.folderEnabled && { suffix: '/folder', icon: 'clip', label: 'Project files', group: 'code' },
		{ suffix: '/memory', icon: 'memory', label: 'Memory' },
		{ suffix: '/deploys', icon: 'deploys', label: 'Deploys', group: 'code', count: some(o?.deploysRunning, 'running') },
		{ suffix: '/actions', icon: 'play', label: 'Actions', group: 'code' },
		o?.checksEnabled && { suffix: '/checks', icon: 'check', label: 'Checks', group: 'code' },
		{ suffix: '/spend', icon: 'spend', label: 'Spend' },
		{ suffix: '/worktrees', icon: 'worktrees', label: 'Worktrees', group: 'code' },
		me.isAdmin && { suffix: '/settings', icon: 'config', label: 'Settings' }
	];
	return pages.filter((p) => !!p);
}
