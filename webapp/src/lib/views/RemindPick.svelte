<script lang="ts">
	import { REMIND } from './messages';
	/** The reminder for the message in a composer. */
	let { value = $bindable('') }: { value?: string } = $props();
</script>

<label>
	<span>Remind me if nobody answers</span>
	<select bind:value>
		{#each REMIND as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
	</select>
</label>

<style>
	label {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 0 6px 0 14px;
		font-size: 14px;
		line-height: 18px;
		color: var(--sec);
	}
	select {
		flex: none;
		field-sizing: content;
		min-height: 44px;
		padding: 0 6px;
		border: 0;
		border-radius: 12px;
		background: none;
		/* Under 16px, iOS zooms the page when the field takes focus. */
		font-size: 16px;
		font-weight: 500;
		color: var(--ink);
	}
	:global([data-ui='mac']) label {
		justify-content: flex-start;
		font-size: 13px;
	}
	:global([data-ui='mac']) select {
		min-height: 30px;
		font-size: 13px;
	}
</style>
