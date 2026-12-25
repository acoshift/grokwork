import { param } from '#lib/nav.ts';

/** The ?repo=owner/name the address picks, or nothing for the project's first.
 * Links the server writes say ?owner=owner&repo=name. */
export function repoParam(): { owner?: string; repo?: string } {
	const [a, b] = param('repo').split('/');
	const [owner, repo] = b ? [a, b] : [param('owner'), a];
	return owner && repo ? { owner, repo } : {};
}
export const repoSlug = (owner?: string, repo?: string) => (owner && repo ? `${owner}/${repo}` : undefined);
