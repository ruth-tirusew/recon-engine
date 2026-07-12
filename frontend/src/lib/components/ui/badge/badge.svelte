<script lang="ts" module>
  import { cn, type ClassValue } from "$lib/utils";
  import { type VariantProps, tv } from "tailwind-variants";

  export const badgeVariants = tv({
    base: "inline-flex items-center rounded-sm border px-2.5 py-0.5 text-xs font-semibold transition-colors focus:outline-none focus:ring-2 focus:ring-ring",
    variants: {
      variant: {
        default: "border-transparent bg-primary text-primary-foreground shadow",
        secondary: "border-transparent bg-secondary text-secondary-foreground",
        destructive: "border-transparent bg-destructive text-white shadow",
        outline: "text-foreground"
      }
    },
    defaultVariants: {
      variant: "default"
    }
  });

  export type BadgeVariant = VariantProps<typeof badgeVariants>["variant"];
</script>

<script lang="ts">
  let {
    class: className,
    variant = "default",
    children
  }: { class?: ClassValue; variant?: BadgeVariant; children?: import("svelte").Snippet } = $props();
</script>

<div class={cn(badgeVariants({ variant }), className)}>
  {@render children?.()}
</div>
