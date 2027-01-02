<script lang="ts">
	import { path } from '#lib/api.ts';
	import { shortRef } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import type { BoundIssue } from '#lib/types.ts';
	import { Row } from '#lib/ui/index.ts';
	// The issues and tickets of a session or a case, as rows for a Section.
	let { issues, project }: { issues: BoundIssue[]; project?: string } = $props();

	const name = (i: BoundIssue) => shortRef(i.displayRef ?? '');
	function link(i: BoundIssue): { href?: string; external?: boolean } {
		const id = [i.customId, i.clickUpId, i.identifier, i.displayRef].find((v) => v && !v.includes('://'));
		if (project) {
			if (i.provider === 'clickup' && id) return { href: to(path('projects', project, 'clickup', id)) };
			if (i.provider === 'linear' && id) return { href: to(path('projects', project, 'linear', id)) };
			if (!i.provider?.match(/clickup|linear/) && i.number)
				return { href: to(path('projects', project, 'issues', i.number), { repo: i.owner && i.repo ? `${i.owner}/${i.repo}` : '' }) };
		}
		return i.url?.startsWith('https://') ? { href: i.url, external: true } : {};
	}
</script>

{#each issues as i (i.url || i.displayRef)}
	<Row {...link(i)} title={i.title || name(i)} sub={[i.keyword, i.title ? name(i) : ''].filter(Boolean).join(' ')} />
{/each}
