<script lang="ts">
	let { title, items }: { title: string; items?: string[] | null } = $props();
</script>

{#if items?.length}
	<div>
		<h3>{title}</h3>
		<ul>{#each items as i, n (n)}<li>{i}</li>{/each}</ul>
	</div>
{/if}

<style>
	h3 {
		margin-bottom: 4px;
		font-size: 1em;
		font-weight: 600;
	}
	ul {
		padding-left: 1.2em;
		line-height: 1.45;
		overflow-wrap: anywhere;
	}
	li + li {
		margin-top: 2px;
	}
</style>
