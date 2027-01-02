<script lang="ts">
	import { person } from '#lib/format.ts';
	import Avatar from './Avatar.svelte';
	// Somebody as the value of a KV: their picture and name.
	let { id, name }: { id?: string; name?: string } = $props();
</script>

<span class="person"><Avatar {id} name={person(name, id)} size={24} /><span>{person(name, id)}</span></span>

<style>
	.person {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		min-width: 0;
		vertical-align: middle;
	}
	.person > span {
		min-width: 0;
	}
</style>
