import { param } from '#lib/nav.ts';

/** The ?repo=owner/name the address picks, or nothing for the project's first. */
export function repoParam(): { owner?: string; repo?: string } {
	const [owner, repo] = param('repo').split('/');
	return owner && repo ? { owner, repo } : {};
}
export const repoSlug = (owner?: string, repo?: string) => (owner && repo ? `${owner}/${repo}` : undefined);
