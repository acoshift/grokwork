<script lang="ts">
	import { say, type Step } from '#lib/slashes.ts';
	// Where a piece of work is: Code, Checks, Review, Merge. slashes.ts works them out.
	let { steps, names }: { steps: Step[]; names?: string[] } = $props();
</script>

<span class="slashes" role="img" aria-label={say(steps, names)}>{#each steps as s, i (i)}<i class={s}></i>{/each}</span>

<style>
	.slashes {
		display: inline-flex;
		flex: none;
		gap: 3px;
		height: 14px;
		/* The slant reaches past the box on both sides. */
		margin: 0 3px;
	}
	i {
		width: 6px;
		border-radius: 2px;
		background: var(--off);
		transform: skewX(-25deg);
	}
	.done {
		background: var(--ink);
	}
	.run {
		background: var(--run);
	}
	.ok {
		background: var(--ok);
	}
	.wait {
		background: var(--wait);
	}
	.stop {
		background: var(--stop);
	}
</style>
