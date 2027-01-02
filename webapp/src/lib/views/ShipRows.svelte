<script lang="ts">
	import type { Snippet } from 'svelte';
	import { ago, person, refName } from '#lib/format.ts';
	import { prPath, sessionPath, to } from '#lib/nav.ts';
	import { shipWork } from '#lib/slashes.ts';
	import type { ShipRow } from '#lib/types.ts';
	import { WorkRow } from '#lib/ui/index.ts';
	// Pull requests of the ship board, as rows for a Section. action is one button for a
	// row, which only the Mac shows.
	let { rows, action }: { rows: ShipRow[]; action?: Snippet<[ShipRow]> } = $props();
</script>

{#each rows as r (`${r.project}/${r.ghOwner}/${r.ghRepo}/${r.number}`)}
	{#snippet button()}{@render action?.(r)}{/snippet}
	<WorkRow
		href={to(r.ghOwner && r.ghRepo ? prPath(r.ghOwner, r.ghRepo, r.number) : sessionPath(r.sessionId ?? ''), { project: r.project })}
		title={r.title || r.goal || `#${r.number}`}
		work={shipWork(r)}
		where={refName(r.ghRepo || r.project, r.number)}
		who={r.imported ? undefined : person(r.ownerName, r.ownerId)}
		when={ago(r.createdAt, true)}
		action={action ? button : undefined}
	/>
{/each}
