import { useEffect, useMemo, useRef, useState } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { ArrowLeft, ArrowRight, ExternalLink, FileText, List, PanelLeft } from "lucide-react";

import { GITHUB_REPO_URL, SiteFooter, SiteHeader } from "@/components/site/SiteChrome";
import { Button } from "@/components/ui/button";
import {
  CodeBlock,
  CodeBlockActions,
  CodeBlockContent,
  CodeBlockCopyButton,
  CodeBlockHeader,
  CodeBlockTitle,
} from "@/components/ui/code-block";
import { CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { Sheet, SheetContent, SheetHeader, SheetTitle, SheetTrigger } from "@/components/ui/sheet";
import { ALL_DOCS, DOC_SECTIONS, extractHeadings, findDoc, sectionForDoc, slugifyHeading } from "@/docs/catalog";
import { pickLocale, type DocPage } from "@/docs/types";
import type { Plane } from "@/hooks/useControlPlane";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";

/** Product documentation site rendered at `/docs` and `/docs/:slug`. */
export function DocsPage({ plane, slug }: { plane: Plane; slug: string | null }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const meta = plane.meta.meta;
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const [searchOpen, setSearchOpen] = useState(false);
  const [sidebarOpen, setSidebarOpen] = useState(false);

  const doc = useMemo(() => findDoc(slug), [slug]);
  const section = useMemo(() => sectionForDoc(doc), [doc]);
  const markdown = useMemo(() => pickLocale(doc.body, locale), [doc, locale]);
  const headings = useMemo(() => extractHeadings(markdown), [markdown]);

  const docIndex = ALL_DOCS.findIndex((item) => item.slug === doc.slug);
  const prevDoc = docIndex > 0 ? ALL_DOCS[docIndex - 1] : null;
  const nextDoc = docIndex >= 0 && docIndex < ALL_DOCS.length - 1 ? ALL_DOCS[docIndex + 1] : null;

  useEffect(() => {
    const title = pickLocale(doc.title, locale);
    document.title = `${title} · PodGents ${zh ? "文档" : "Docs"}`;
  }, [doc, locale, zh]);

  useEffect(() => {
    if (scrollRef.current) scrollRef.current.scrollTop = 0;
  }, [doc.slug]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setSearchOpen((open) => !open);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  function openDoc(target: string) {
    setSidebarOpen(false);
    setSearchOpen(false);
    navigate(`docs/${target}`);
  }

  function scrollToHeading(id: string) {
    document.getElementById(id)?.scrollIntoView({ behavior: "smooth", block: "start" });
  }

  const sidebarNav = (
    <nav className="flex flex-col gap-5" aria-label={zh ? "文档目录" : "Documentation"}>
      {DOC_SECTIONS.map((group) => (
        <div key={group.id} className="flex flex-col gap-1">
          <div className="px-2.5 pb-1 text-micro font-semibold uppercase tracking-[0.04em] text-ink-3">
            {pickLocale(group.title, locale)}
          </div>
          {group.pages.map((page) => {
            const active = page.slug === doc.slug;
            return (
              <button
                key={page.slug}
                type="button"
                onClick={() => openDoc(page.slug)}
                className={cn(
                  "flex w-full items-center rounded-sm px-2.5 py-1.5 text-left text-body transition-colors",
                  active
                    ? "bg-sage-100 font-semibold text-brand-soft"
                    : "text-ink-2 hover:bg-surface-3/70 hover:text-ink",
                )}
              >
                <span className="truncate">{pickLocale(page.title, locale)}</span>
              </button>
            );
          })}
        </div>
      ))}
    </nav>
  );

  const mobileTrigger = (
    <Sheet open={sidebarOpen} onOpenChange={setSidebarOpen}>
      <SheetTrigger asChild>
        <Button variant="ghost" size="icon" className="desk:hidden" aria-label={zh ? "打开文档目录" : "Open docs navigation"}>
          <PanelLeft className="size-4" />
        </Button>
      </SheetTrigger>
      <SheetContent side="left" className="w-[min(85vw,290px)] overflow-y-auto bg-surface p-5 pt-[calc(1.25rem+var(--safe-top))] pb-[calc(1.25rem+var(--safe-bottom))]">
        <SheetHeader className="mb-4 text-left">
          <SheetTitle className="text-base font-bold text-ink">{zh ? "文档目录" : "Documentation"}</SheetTitle>
        </SheetHeader>
        {sidebarNav}
      </SheetContent>
    </Sheet>
  );

  return (
    <div ref={scrollRef} className="h-full overflow-y-auto scroll-smooth bg-bg text-ink">
      <SiteHeader
        mode="docs"
        onOpenSearch={() => setSearchOpen(true)}
        mobileDocsTrigger={mobileTrigger}
      />

      <div className="mx-auto grid max-w-[1240px] gap-8 px-4 py-8 desk:grid-cols-[260px_minmax(0,1fr)] desk:px-6 lg:grid-cols-[260px_minmax(0,1fr)_210px]">
        {/* Left Sidebar */}
        <aside className="hidden desk:block">
          <div className="sticky top-24 max-h-[calc(100dvh-7rem)] overflow-y-auto pr-2">
            {sidebarNav}
          </div>
        </aside>

        {/* Article */}
        <article className="min-w-0">
          <div className="mb-2 flex items-center gap-2 text-tiny font-medium text-brand-soft">
            <span>{section ? pickLocale(section.title, locale) : zh ? "文档" : "Docs"}</span>
          </div>

          <h1 className="m-0 text-[28px] font-bold leading-[1.2] tracking-[-0.02em] text-ink desk:text-[34px]">
            {pickLocale(doc.title, locale)}
          </h1>
          <p className="m-0 mt-3 text-lead text-ink-2">
            {pickLocale(doc.summary, locale)}
          </p>

          {headings.length > 0 ? (
            <details className="mt-5 rounded-xl border border-line bg-surface px-3.5 py-2.5 lg:hidden">
              <summary className="flex cursor-pointer list-none items-center gap-1.5 text-small font-medium text-ink-2">
                <List className="size-3.5 text-ink-3" aria-hidden="true" />
                <span>{zh ? "本页目录" : "On this page"}</span>
              </summary>
              <div className="mt-2.5 flex flex-col gap-1 border-l border-line pl-3">
                {headings.map((heading) => (
                  <button
                    key={heading.id}
                    type="button"
                    onClick={() => scrollToHeading(heading.id)}
                    className={cn(
                      "py-1 text-left text-small text-ink-3 transition-colors hover:text-ink",
                      heading.level === 3 ? "pl-3" : "",
                    )}
                  >
                    {heading.text}
                  </button>
                ))}
              </div>
            </details>
          ) : null}

          <div className="mt-6 border-t border-line pt-6 desk:mt-8 desk:pt-7">
            <DocsMarkdown content={markdown} />
          </div>

          {/* Footer metadata & prev/next navigation */}
          <div className="mt-12 border-t border-line pt-6">
            {doc.repoPath ? (
              <div className="mb-6 flex justify-end">
                <a
                  href={`${GITHUB_REPO_URL}/blob/main/${doc.repoPath}`}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1.5 text-small text-ink-3 transition-colors hover:text-ink"
                >
                  {zh ? "在 GitHub 查看对应源文件" : "View source on GitHub"}
                  <ExternalLink className="size-3.5" aria-hidden="true" />
                </a>
              </div>
            ) : null}

            <div className="grid gap-3 sm:grid-cols-2">
              {prevDoc ? (
                <PagerCard direction="prev" page={prevDoc} onClick={() => openDoc(prevDoc.slug)} />
              ) : (
                <div className="hidden sm:block" />
              )}
              {nextDoc ? (
                <PagerCard direction="next" page={nextDoc} onClick={() => openDoc(nextDoc.slug)} />
              ) : null}
            </div>
          </div>
        </article>

        {/* Right TOC */}
        <aside className="hidden lg:block">
          {headings.length > 0 ? (
            <div className="sticky top-24 max-h-[calc(100dvh-7rem)] overflow-y-auto">
              <div className="mb-2.5 flex items-center gap-1.5 text-micro font-semibold uppercase tracking-[0.04em] text-ink-3">
                <List className="size-3.5" aria-hidden="true" />
                {zh ? "本页目录" : "On this page"}
              </div>
              <div className="flex flex-col gap-1 border-l border-line pl-3">
                {headings.map((heading) => (
                  <button
                    key={heading.id}
                    type="button"
                    onClick={() => scrollToHeading(heading.id)}
                    className={cn(
                      "py-1 text-left text-tiny text-ink-3 transition-colors hover:text-ink",
                      heading.level === 3 ? "pl-3" : "",
                    )}
                  >
                    {heading.text}
                  </button>
                ))}
              </div>
            </div>
          ) : null}
        </aside>
      </div>

      <SiteFooter meta={meta} />

      {/* Search Dialog (Cmd+K) */}
      <CommandDialog
        open={searchOpen}
        onOpenChange={setSearchOpen}
        title={zh ? "搜索产品文档" : "Search documentation"}
      >
        <CommandInput placeholder={zh ? "搜索 PodGents 文档…" : "Search PodGents docs…"} />
        <CommandList>
          <CommandEmpty>{zh ? "没有找到匹配的文档。" : "No matching documentation found."}</CommandEmpty>
          {DOC_SECTIONS.map((group) => (
            <CommandGroup key={group.id} heading={pickLocale(group.title, locale)}>
              {group.pages.map((page) => (
                <CommandItem
                  key={page.slug}
                  value={`${pickLocale(page.title, locale)} ${pickLocale(page.summary, locale)} ${page.slug}`}
                  onSelect={() => openDoc(page.slug)}
                >
                  <FileText className="size-4 text-ink-3" aria-hidden="true" />
                  <div className="min-w-0 flex-1">
                    <div className="truncate font-medium text-ink">{pickLocale(page.title, locale)}</div>
                    <div className="truncate text-tiny text-ink-3">{pickLocale(page.summary, locale)}</div>
                  </div>
                </CommandItem>
              ))}
            </CommandGroup>
          ))}
        </CommandList>
      </CommandDialog>
    </div>
  );
}

function PagerCard({
  direction,
  page,
  onClick,
}: {
  direction: "prev" | "next";
  page: DocPage;
  onClick: () => void;
}) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "flex flex-col gap-1 rounded-lg border border-line bg-surface p-4 transition-colors hover:border-line-2 hover:bg-surface-2",
        direction === "next" ? "items-end text-right" : "items-start text-left",
      )}
    >
      <span className="inline-flex items-center gap-1 text-micro font-medium text-ink-3">
        {direction === "prev" ? <ArrowLeft className="size-3" aria-hidden="true" /> : null}
        {direction === "prev" ? (zh ? "上一篇" : "Previous") : zh ? "下一篇" : "Next"}
        {direction === "next" ? <ArrowRight className="size-3" aria-hidden="true" /> : null}
      </span>
      <span className="text-body font-semibold text-ink">{pickLocale(page.title, locale)}</span>
    </button>
  );
}

function DocsMarkdown({ content }: { content: string }) {
  return (
    <div className="flex flex-col gap-4 text-base leading-[1.75] text-ink-2">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        components={{
          h2: ({ children }) => {
            const text = extractPlainText(children);
            const id = slugifyHeading(text);
            return (
              <h2
                id={id}
                className="m-0 mt-6 scroll-mt-24 border-b border-line-soft pb-2 text-heading font-bold tracking-[-0.015em] text-ink first:mt-0"
              >
                {children}
              </h2>
            );
          },
          h3: ({ children }) => {
            const text = extractPlainText(children);
            const id = slugifyHeading(text);
            return (
              <h3 id={id} className="m-0 mt-4 scroll-mt-24 text-title-lg font-semibold text-ink">
                {children}
              </h3>
            );
          },
          p: ({ children }) => <p className="m-0">{children}</p>,
          ul: ({ children }) => <ul className="m-0 flex list-disc flex-col gap-1.5 pl-5">{children}</ul>,
          ol: ({ children }) => <ol className="m-0 flex list-decimal flex-col gap-1.5 pl-5">{children}</ol>,
          li: ({ children }) => <li className="pl-0.5">{children}</li>,
          strong: ({ children }) => <strong className="font-semibold text-ink">{children}</strong>,
          blockquote: ({ children }) => (
            <blockquote className="m-0 rounded-lg border border-sage-200 bg-sage-50/70 px-4 py-3 text-body text-ink-2">
              {children}
            </blockquote>
          ),
          a: ({ href, children }) => {
            const external = href?.startsWith("http://") || href?.startsWith("https://") || href?.startsWith("mailto:");
            return (
              <a
                href={href}
                target={external ? "_blank" : undefined}
                rel={external ? "noopener noreferrer" : undefined}
                className="font-medium text-brand-500 underline decoration-brand-400/50 underline-offset-4 transition-colors hover:text-brand-600 [overflow-wrap:anywhere]"
              >
                {children}
              </a>
            );
          },
          table: ({ children }) => (
            <div className="my-1 max-w-full overflow-x-auto rounded-lg border border-line bg-surface">
              <table className="w-full min-w-[420px] border-collapse text-left text-body">{children}</table>
            </div>
          ),
          thead: ({ children }) => <thead className="border-b border-line bg-surface-2 text-small text-ink">{children}</thead>,
          tbody: ({ children }) => <tbody className="divide-y divide-line-soft">{children}</tbody>,
          th: ({ children }) => <th className="px-3.5 py-2.5 font-semibold">{children}</th>,
          td: ({ children }) => <td className="px-3.5 py-2.5 align-top">{children}</td>,
          pre: ({ children }) => <>{children}</>,
          code: ({ className, children }) => {
            const match = /language-([\w-]+)/.exec(className ?? "");
            const raw = String(children).replace(/\n$/, "");
            const isBlock = Boolean(match) || raw.includes("\n");
            if (!isBlock) {
              return (
                <code className="rounded-xs border border-line-soft bg-surface-3 px-1.5 py-0.5 font-mono text-[0.88em] text-ink [overflow-wrap:anywhere]">
                  {children}
                </code>
              );
            }
            const lang = match?.[1] ?? "text";
            return (
              <CodeBlock className="my-1">
                <CodeBlockHeader>
                  <CodeBlockTitle>{lang}</CodeBlockTitle>
                  <CodeBlockActions>
                    <CodeBlockCopyButton value={raw} />
                  </CodeBlockActions>
                </CodeBlockHeader>
                <CodeBlockContent>{raw}</CodeBlockContent>
              </CodeBlock>
            );
          },
        }}
      >
        {content}
      </ReactMarkdown>
    </div>
  );
}

function extractPlainText(node: React.ReactNode): string {
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(extractPlainText).join("");
  if (node && typeof node === "object" && "props" in node) {
    const props = (node as { props?: { children?: React.ReactNode } }).props;
    return extractPlainText(props?.children);
  }
  return "";
}
