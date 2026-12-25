<script lang="ts">
	let { size = 18, label = 'Loading' }: { size?: number; label?: string } = $props();
</script>

<span class="spin" role="status" aria-label={label} style:width="{size}px" style:height="{size}px"></span>

<style>
	.spin {
		display: inline-block;
		flex: none;
		border-radius: 50%;
		border: 2px solid var(--line);
		border-top-color: currentColor;
		animation: spin 0.8s linear infinite;
	}
	@keyframes spin {
		to {
			transform: rotate(1turn);
		}
	}
</style>
