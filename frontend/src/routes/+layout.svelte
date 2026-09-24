<script lang="ts">
  import '../app.css';
  import { page } from '$app/stores';
  import { cn } from '$lib/utils';
  import LayoutDashboard from '@lucide/svelte/icons/layout-dashboard';
  import Upload from '@lucide/svelte/icons/upload';
  import Layers from '@lucide/svelte/icons/layers';
  import LineChart from '@lucide/svelte/icons/line-chart';
  import Settings2 from '@lucide/svelte/icons/settings-2';
  import SlidersHorizontal from '@lucide/svelte/icons/sliders-horizontal';
  import GitCompareArrows from '@lucide/svelte/icons/git-compare-arrows';
  import Columns3 from '@lucide/svelte/icons/columns-3';

  const nav = [
    { href: '/', label: 'Dashboard', icon: LayoutDashboard },
    { href: '/upload', label: 'Upload', icon: Upload },
    { href: '/batches', label: 'Batches', icon: Layers },
    { href: '/position', label: 'Position', icon: LineChart },
    { href: '/mappings', label: 'Mappings', icon: Columns3 },
    { href: '/rules', label: 'Rules', icon: Settings2 },
    { href: '/settings', label: 'Config', icon: SlidersHorizontal }
  ];

  function active(href: string, pathname: string) {
    if (href === '/') return pathname === '/';
    return pathname.startsWith(href);
  }
</script>

<div class="min-h-screen bg-muted/40">
  <aside class="fixed inset-y-0 left-0 z-30 hidden w-64 border-r bg-card md:flex md:flex-col">
    <div class="flex h-16 items-center gap-2 border-b px-6">
      <div class="flex size-8 items-center justify-center rounded-sm bg-primary text-primary-foreground">
        <GitCompareArrows class="size-4" />
      </div>
      <div>
        <div class="text-sm font-semibold">Recon Engine</div>
        <div class="text-xs text-muted-foreground">GL ↔ Fineract</div>
      </div>
    </div>
    <nav class="flex-1 space-y-1 p-4">
      {#each nav as item}
        <a
          href={item.href}
          class={cn(
            'flex items-center gap-3 rounded-sm px-3 py-2 text-sm font-medium transition-colors',
            active(item.href, $page.url.pathname)
              ? 'bg-primary text-primary-foreground shadow-sm'
              : 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
          )}
        >
          <item.icon class="size-4" />
          {item.label}
        </a>
      {/each}
    </nav>
    <div class="border-t p-4 text-xs text-muted-foreground">
      Visibility before write-back. All actions are dry-run by default.
    </div>
  </aside>

  <div class="md:pl-64">
    <header class="sticky top-0 z-20 border-b bg-background/95 backdrop-blur">
      <div class="flex h-16 w-full items-center px-4 md:px-16">
        <div class="md:hidden font-semibold">Recon Engine</div>
        <div class="ml-auto text-sm text-muted-foreground hidden sm:block">
          Analytical reconciliation dashboard
        </div>
      </div>
    </header>
    <main class="w-full px-4 py-6 md:px-16 md:py-8">
      <slot />
    </main>
  </div>
</div>
