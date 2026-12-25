<script lang="ts">
	import type { GitHubRepoRef, LiveRun, SessionFile } from '#lib/types.ts';
	import { Btn, Markdown, Spinner } from '#lib/ui/index.ts';
	import type { ConfirmOptions } from '#lib/ui/dialogs.svelte.ts';
	import SessionFiles from './SessionFiles.svelte';
	interface Props {
		run: LiveRun;
		id?: string;
		files?: SessionFile[];
		project?: string;
		repos?: GitHubRepoRef[];
		onstop?: () => unknown;
		stop?: ConfirmOptions;
	}
	let { run, id, files, project, repos, onstop, stop }: Props = $props();
</script>

<article>
	{#if run.prompt}<div class="ask"><Markdown text={run.prompt} {project} {repos} /></div>{/if}
	{#if run.liveText}<Markdown text={run.liveText} {project} {repos} />{/if}
	{#if id}<SessionFiles {id} {files} from="run" />{/if}
	{#if run.phases}<p class="small sec">{run.phases}</p>{/if}
	<div class="now">
		<Spinner size={15} label="Running" />
		<span class="grow">{run.activity || 'Working'}</span>
		<span class="sec nums">{run.elapsed}</span>
		{#if onstop}<Btn onclick={onstop} confirm={stop}>Stop</Btn>{/if}
	</div>
</article>

<style>
	article {
		display: flex;
		flex-direction: column;
		gap: 10px;
		min-width: 0;
	}
	.ask {
		padding: 10px 15px;
		border-radius: 20px;
		background: light-dark(#e6e6ec, #26262a);
		max-height: 340px;
		overflow-y: auto;
	}
	.now {
		display: flex;
		align-items: center;
		gap: 10px;
		min-height: 48px;
		padding: 6px 8px 6px 14px;
		border-radius: 99px;
		box-shadow: inset 0 0 0 0.5px var(--line);
		font-size: 14px;
	}
	:global([data-ui='mac']) .ask {
		padding: 9px 12px;
		border-radius: 8px;
		background: var(--fill);
	}
	:global([data-ui='mac']) .now {
		min-height: 38px;
		border-radius: 8px;
		font-size: 13px;
	}
</style>
