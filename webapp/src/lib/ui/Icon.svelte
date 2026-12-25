<script lang="ts">
	import { icons, type IconName } from './icons';
	let { name, size = 20, weight = 1.8 }: { name: IconName; size?: number; weight?: number } = $props();
</script>

<svg
	width={size}
	height={size}
	viewBox="0 0 24 24"
	fill="none"
	stroke="currentColor"
	stroke-width={weight}
	stroke-linecap="round"
	stroke-linejoin="round"
	aria-hidden="true"
>
	{@html icons[name]}
</svg>
