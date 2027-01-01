<script lang="ts">
	import { ago, exact } from '#lib/format.ts';
	import type { CommentRow } from '#lib/types.ts';
	import { Markdown, Section } from '#lib/ui/index.ts';
	let { comments, omitted = 0, project, repo }: { comments?: CommentRow[]; omitted?: number; project?: string; repo?: string } = $props();
</script>

{#if comments?.length || omitted}
	<Section title="Comments" foot={omitted ? `${omitted} older comments are not shown.` : undefined}>
		{#each comments ?? [] as c, i (c.url || i)}
			<article>
				<div class="who">
					<strong>{c.author}</strong>
					{#if c.url}<a href={c.url} target="_blank" rel="noopener noreferrer" title={exact(c.createdAt)}>{ago(c.createdAt) || 'GitHub'}</a>{:else}<span>{ago(c.createdAt)}</span>{/if}
				</div>
				<Markdown text={c.body} {project} {repo} />
			</article>
		{/each}
	</Section>
{/if}

<style>
	article {
		padding: 13px 16px;
	}
	article + article {
		border-top: 0.5px solid var(--line);
	}
	.who {
		display: flex;
		gap: 8px;
		margin-bottom: 6px;
		font-size: 13px;
		color: var(--sec);
	}
	strong {
		color: var(--ink);
	}
	:global([data-ui='mac']) article {
		padding: 12px 0;
	}
</style>
