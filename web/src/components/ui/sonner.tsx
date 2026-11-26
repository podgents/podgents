import { Toaster as Sonner } from "sonner"

import { usePreferences } from "@/providers/preferences"

/**
 * shadcn Sonner (Radix-based toast solution). Theme and reduced motion come from
 * PodGents's own preferences instead of a second theme state from next-themes;
 * visuals are determined by the custom content in `toast.tsx`.
 */
type ToasterProps = React.ComponentProps<typeof Sonner>

function Toaster(props: ToasterProps) {
  const { resolvedTheme } = usePreferences()

  return (
    <Sonner
      theme={resolvedTheme}
      position="bottom-center"
      offset={24}
      gap={8}
      duration={2600}
      visibleToasts={3}
      closeButton={false}
      // On narrow screens sonner sets the overlay to left/right 16px insets and width:100%,
      // pushing content right; let width be driven by side insets so toasts stay centered.
      className="podgents-toaster [@media(max-width:600px)]:!w-auto"
      toastOptions={{
        unstyled: false,
        classNames: {
          // The toast row (sonner's li) is absolutely positioned at the left edge of the
          // centered container, so it drifts left when narrowed; left/right 0 plus auto
          // margins re-center it while the row still shrinks to content.
          toast:
            "!bg-transparent !border-0 !shadow-none !p-0 !rounded-none !min-h-0 !text-ink-2 !left-0 !right-0 !w-fit !mx-auto",
          title: "!text-body",
          description: "!text-tiny",
        },
      }}
      style={{ "--normal-bg": "transparent", "--normal-border": "transparent" } as React.CSSProperties}
      {...props}
    />
  )
}

export { Toaster }
