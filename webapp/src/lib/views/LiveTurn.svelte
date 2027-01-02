<script lang="ts">
	import type { LiveRun, SessionFile } from '#lib/types.ts';
	import { Btn, Markdown } from '#lib/ui/index.ts';
	import type { ConfirmOptions } from '#lib/ui/dialogs.svelte.ts';
	import SessionFiles from './SessionFiles.svelte';
	interface Props {
		run: LiveRun;
		id?: string;
		/** As in SessionFiles. */
		base?: string;
		files?: SessionFile[];
		/** How many turns there were before it. */
		after?: number;
		project?: string;
		onstop?: () => unknown;
		stop?: ConfirmOptions;
	}
	let { run, id, base, files, after, project, onstop, stop }: Props = $props();
</script>

<article>
	{#if run.prompt}<div class="bubble"><Markdown text={run.prompt} {project} /></div>{/if}
	{#if id}<SessionFiles {id} {base} {files} from="run" run={after} sent />{/if}
	{#if run.liveText}<Markdown text={run.liveText} {project} plain />{/if}
	<div class="now">
		<!-- The server marks the current step in bold, as in Discord. -->
		{#if run.phases}<p>{#each run.phases.split('**') as part, i (i)}{#if i % 2}<strong>{part}</strong>{:else}{part.replaceAll('·', ',')}{/if}{/each}</p>{/if}
		<p class="act" title={run.activity}><span>{run.activity || 'Working'}</span> <span class="sec nums">{run.elapsed}</span></p>
	</div>
	{#if onstop}<div><Btn onclick={onstop} confirm={stop}>Stop</Btn></div>{/if}
</article>

<style>
	article {
		display: flex;
		flex-direction: column;
		gap: 14px;
		min-width: 0;
	}
	.now {
		font-size: var(--sub);
		line-height: 23px;
		color: var(--sec);
	}
	/* Commands and paths can be long, and change every few seconds. */
	.act {
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 3;
		line-clamp: 3;
		overflow: hidden;
		overflow-wrap: anywhere;
		color: var(--run);
	}
	strong {
		font-weight: 600;
	}
	.act .sec {
		margin-left: 6px;
	}
	:global([data-ui='mac']) .now {
		line-height: 21px;
	}
</style>
