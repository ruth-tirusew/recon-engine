<script lang="ts" module>
  import { cn } from "$lib/utils";
  import type { ClassValue } from "clsx";
  import type { HTMLButtonAttributes, HTMLAnchorAttributes } from "svelte/elements";
  import { type VariantProps, tv } from "tailwind-variants";

  export const buttonVariants = tv({
    base: "inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-sm text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:size-4 [&_svg]:shrink-0",
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground shadow hover:bg-primary/90",
        destructive: "bg-destructive text-white shadow-sm hover:bg-destructive/90",
        outline: "border border-input bg-background shadow-sm hover:bg-accent hover:text-accent-foreground",
        secondary: "bg-secondary text-secondary-foreground shadow-sm hover:bg-secondary/80",
        ghost: "hover:bg-accent hover:text-accent-foreground",
        link: "text-primary underline-offset-4 hover:underline"
      },
      size: {
        default: "h-9 px-4 py-2",
        sm: "h-8 rounded-sm px-3 text-xs",
        lg: "h-10 rounded-sm px-8",
        icon: "h-9 w-9"
      }
    },
    defaultVariants: {
      variant: "default",
      size: "default"
    }
  });

  export type ButtonVariant = VariantProps<typeof buttonVariants>["variant"];
  export type ButtonSize = VariantProps<typeof buttonVariants>["size"];
</script>

<script lang="ts">
  type Props = {
    variant?: ButtonVariant;
    size?: ButtonSize;
    class?: ClassValue;
    href?: string;
    type?: HTMLButtonAttributes["type"];
    disabled?: boolean;
    children?: import("svelte").Snippet;
  };

  let {
    class: className,
    variant = "default",
    size = "default",
    href,
    type = "button",
    disabled = false,
    children,
    ...restProps
  }: Props & Record<string, unknown> = $props();
</script>

{#if href}
  <a {href} class={cn(buttonVariants({ variant, size }), className)} {...restProps}>
    {@render children?.()}
  </a>
{:else}
  <button {type} {disabled} class={cn(buttonVariants({ variant, size }), className)} {...restProps}>
    {@render children?.()}
  </button>
{/if}
