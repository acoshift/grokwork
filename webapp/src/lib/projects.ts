import { me } from './me.svelte';
import type { ProjectOverview } from './types';
import type { IconName } from './ui/icons';

export interface ProjectPage {
	suffix: string;
	icon: IconName;
	label: string;
}

/** The pages a project has. An integration that is off has none. Until the
 * overview arrives, only the ones every project has are listed. */
export function projectNav(project: string, o: ProjectOverview | undefined): ProjectPage[] {
	const pages: (ProjectPage | false | undefined)[] = [
		{ suffix: '', icon: 'projects', label: 'Overview' },
		me.canAgent && { suffix: '/agent', icon: 'agent', label: 'Agent' },
		{ suffix: '/sessions', icon: 'sessions', label: 'Sessions' },
		{ suffix: '/schedules', icon: 'clock', label: 'Schedules' },
		{ suffix: '/cases', icon: 'cases', label: 'Cases' },
		{ suffix: '/ship', icon: 'ship', label: 'Ship' },
		{ suffix: '/issues', icon: 'issue', label: 'Issues' },
		o?.linearEnabled && { suffix: '/linear', icon: 'linear', label: 'Linear' },
		o?.clickUpEnabled && { suffix: '/clickup', icon: 'list', label: 'ClickUp' },
		!!o?.errorSources?.length && { suffix: '/errors', icon: 'warn', label: 'Errors' },
		{ suffix: '/commits', icon: 'history', label: 'Commits' },
		{ suffix: '/code', icon: 'code', label: 'Code' },
		o?.storageEnabled && { suffix: '/files', icon: 'folder', label: 'Files' },
		o?.folderEnabled && { suffix: '/folder', icon: 'clip', label: 'Project files' },
		{ suffix: '/memory', icon: 'memory', label: 'Memory' },
		{ suffix: '/deploys', icon: 'deploys', label: 'Deploys' },
		{ suffix: '/actions', icon: 'play', label: 'Actions' },
		o?.checksEnabled && { suffix: '/checks', icon: 'check', label: 'Checks' },
		{ suffix: '/spend', icon: 'spend', label: 'Spend' },
		{ suffix: '/worktrees', icon: 'worktrees', label: 'Worktrees' },
		me.isAdmin && { suffix: '/settings', icon: 'config', label: 'Settings' }
	];
	return pages.filter((p) => !!p);
}
