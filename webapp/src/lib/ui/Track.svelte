<script lang="ts">
	import type { TrackStep } from '#lib/slashes.ts';
	// The slashes of one record, large and with their names. prTrack and caseTrack in
	// slashes.ts make the steps.
	let { steps, label = 'Progress' }: { steps: TrackStep[]; label?: string } = $props();
</script>

<ol aria-label={label}>
	{#each steps as s (s.name)}
		<li class={s.state}>
			<i></i>
			<strong>{s.name}</strong>
			<span>{s.note || (s.state ? '' : 'Not yet')}</span>
		</li>
	{/each}
</ol>

<style>
	ol {
		display: flex;
		gap: 5px;
		padding: 0 7px 0 8px;
		list-style: none;
	}
	li {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
	}
	i {
		height: 34px;
		border-radius: 7px;
		background: var(--c, var(--off));
		transform: skewX(-25deg);
	}
	/* The words start under the lower left corner of the slash. */
	strong,
	span {
		margin-left: -8px;
		padding-right: 4px;
		overflow-wrap: break-word;
	}
	strong {
		margin-top: 10px;
		font-size: 15px;
		line-height: 19px;
		font-weight: 600;
	}
	span {
		font-size: 13px;
		line-height: 17px;
		color: var(--sec);
	}
	.done {
		--c: var(--ink);
	}
	.run {
		--c: var(--run);
	}
	.ok {
		--c: var(--ok);
	}
	.wait {
		--c: var(--wait);
	}
	.stop {
		--c: var(--stop);
	}
	:is(.run, .ok, .wait, .stop) span {
		color: var(--c);
		font-weight: 500;
	}
	:global([data-ui='mac']) strong {
		font-size: 14px;
	}
</style>
