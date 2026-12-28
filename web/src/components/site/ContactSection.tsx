import { useEffect, useState, type ReactNode } from "react";
import { Check, Copy, ExternalLink, Mail, Send } from "lucide-react";

import { GentFigure } from "@/components/gent/GentFigure";
import { CopyEmailButton, GITHUB_REPO_URL, SITE_EMAIL } from "@/components/site/SiteChrome";
import { copyTextToClipboard } from "@/lib/clipboard";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useReveal } from "@/hooks/useReveal";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

export type ContactTopic = "commercial" | "enterprise" | "partnership" | "feedback";

export interface ContactTopicRequest {
  topic: ContactTopic;
  seq: number;
}

/**
 * Direct contact and cooperation inquiry form with email copy and mail-client launch.
 * Works reliably on both static Cloudflare hosting and air-gapped self-hosted instances.
 */
export function ContactSection({
  topicRequest,
  defaultTopic = "commercial",
  title,
  description,
  actions,
  className,
}: {
  topicRequest?: ContactTopicRequest | null;
  defaultTopic?: ContactTopic;
  title?: string;
  description?: string;
  actions?: ReactNode;
  className?: string;
}) {
  const { locale } = useI18n();
  const { toast } = useToast();
  const zh = locale === "zh-CN";
  const reveal = useReveal();

  const [topic, setTopic] = useState<ContactTopic>(topicRequest?.topic ?? defaultTopic);
  const [name, setName] = useState("");
  const [contact, setContact] = useState("");
  const [organization, setOrganization] = useState("");
  const [message, setMessage] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitted, setSubmitted] = useState(false);
  const [copiedPayload, setCopiedPayload] = useState(false);

  useEffect(() => {
    if (topicRequest) {
      setTopic(topicRequest.topic);
      setSubmitted(false);
    }
  }, [topicRequest]);

  const topics: { id: ContactTopic; label: string; subject: string }[] = [
    { id: "commercial", label: zh ? "商业授权" : "Commercial License", subject: "PodGents Commercial License" },
    { id: "enterprise", label: zh ? "企业私有化支持" : "Enterprise Support", subject: "PodGents Enterprise Support" },
    { id: "partnership", label: zh ? "生态与商务合作" : "Partnership", subject: "PodGents Partnership Inquiry" },
    { id: "feedback", label: zh ? "产品交流" : "Product Feedback", subject: "PodGents Feedback" },
  ];

  const activeTopic = topics.find((t) => t.id === topic) ?? topics[0]!;

  function buildSummary(): string {
    const lines = [
      `${zh ? "咨询类型" : "Topic"}: ${activeTopic.label}`,
      `${zh ? "称呼" : "Name"}: ${name.trim() || "-"}`,
      `${zh ? "公司 / 团队" : "Organization"}: ${organization.trim() || "-"}`,
      `${zh ? "联系方式" : "Contact"}: ${contact.trim() || "-"}`,
      "",
      `${zh ? "需求说明" : "Details"}:`,
      message.trim(),
    ];
    return lines.join("\n");
  }

  function buildMailtoHref(): string {
    const subject = `[${activeTopic.subject}] ${organization.trim() || name.trim() || "Inquiry"}`;
    return `mailto:${SITE_EMAIL}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(buildSummary())}`;
  }

  function handleSubmit(event: React.FormEvent) {
    event.preventDefault();
    if (!name.trim() || !contact.trim() || !message.trim()) {
      setError(zh ? "请填写称呼、联系方式与合作需求说明。" : "Please fill in your name, contact info, and message.");
      return;
    }
    setError(null);
    setSubmitted(true);
    toast({
      message: zh ? "已生成合作意向邮件，也可一键复制发送" : "Inquiry prepared—opening mail client or copy below",
      expression: "happy",
    });
    if (typeof window !== "undefined") {
      window.location.href = buildMailtoHref();
    }
  }

  async function handleCopySummary() {
    if (!name.trim() && !contact.trim() && !message.trim()) {
      setError(zh ? "请先填写内容后再复制。" : "Please enter your inquiry details first.");
      return;
    }
    setError(null);
    const fullText = `${zh ? "收件邮箱" : "To"}: ${SITE_EMAIL}\n${buildSummary()}`;
    const ok = await copyTextToClipboard(fullText);
    if (!ok) {
      toast({
        message: zh ? "复制失败，请手动复制内容" : "Unable to copy automatically",
        tone: "error",
      });
      return;
    }
    setCopiedPayload(true);
    toast({
      message: zh ? "已复制合作意向内容，可直接粘贴发送" : "Copied inquiry details to clipboard",
      expression: "happy",
    });
    window.setTimeout(() => setCopiedPayload(false), 2000);
  }

  return (
    <section
      id="contact"
      className={cn("scroll-mt-20 border-t border-line py-20 desk:py-24", className)}
      data-testid="contact-section"
    >
      <div
        ref={reveal.ref}
        className={cn(
          "mx-auto max-w-[1240px] px-4 transition-[opacity,transform] duration-700 ease-ease desk:px-6",
          reveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        <div className="grid gap-6 rounded-[26px] border border-line bg-surface-2 p-4 sm:gap-8 sm:p-8 desk:grid-cols-[0.86fr_1.14fr] desk:gap-12 desk:p-11">
          {/* Left: Direct Channels & Copyable Email */}
          <div className="flex flex-col justify-between gap-8">
            <div className="flex flex-col gap-4">
              <h2 className="m-0 text-[26px] font-bold leading-[1.2] tracking-[-0.025em] text-ink desk:text-[34px]">
                {title ?? (zh ? "合作咨询与商业授权" : "Partnerships & Licensing")}
              </h2>
              <p className="m-0 text-[15px] leading-[1.7] text-ink-2">
                {description ??
                  (zh
                    ? "需要商业化授权、企业私有化落地支持或生态合作？填写右侧意向单，或直接发邮件，我们通常在 7 个工作日内回复。"
                    : "Looking for a commercial license, enterprise deployment support, or ecosystem partnership? Send your details or email us directly—we reply within 7 business days.")}
              </p>

              {/* Prominent Copyable Official Email Card */}
              <div className="mt-2 flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-line bg-surface px-4 py-3.5">
                <a
                  href={`mailto:${SITE_EMAIL}`}
                  className="inline-flex min-w-0 items-center gap-2.5 font-mono text-body font-semibold text-ink transition-colors hover:text-brand-500"
                >
                  <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-sage-100 text-brand-soft">
                    <Mail className="size-4" aria-hidden="true" />
                  </span>
                  <span className="truncate">{SITE_EMAIL}</span>
                </a>
                <CopyEmailButton />
              </div>

              {actions}

              <div className="flex flex-wrap items-center gap-4 pt-1 text-small text-ink-3">
                <a
                  href={`${GITHUB_REPO_URL}/issues`}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1.5 transition-colors hover:text-ink"
                >
                  GitHub Issues
                  <ExternalLink className="size-3.5" aria-hidden="true" />
                </a>
                <span aria-hidden="true" className="text-ink-4">·</span>
                <span>{zh ? "7 个工作日内响应" : "Reply within 7 business days"}</span>
              </div>
            </div>

            <div className="hidden items-end justify-start desk:flex">
              <GentFigure who="gent" expression="happy" pose="wave" width={124} />
            </div>
          </div>

          {/* Right: Structured Cooperation Form */}
          <form
            onSubmit={handleSubmit}
            className="flex flex-col gap-4 rounded-2xl border border-line bg-surface p-4 sm:p-6"
            noValidate
          >
            <div className="flex flex-wrap gap-1.5" role="radiogroup" aria-label={zh ? "咨询类型" : "Inquiry type"}>
              {topics.map((item) => {
                const active = topic === item.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    role="radio"
                    aria-checked={active}
                    onClick={() => {
                      setTopic(item.id);
                      setSubmitted(false);
                    }}
                    className={cn(
                      "rounded-pill border px-3 py-1.5 text-tiny font-medium transition-colors",
                      active
                        ? "border-brand-solid bg-brand-solid text-on-brand"
                        : "border-line bg-surface-2 text-ink-2 hover:border-brand-400 hover:text-ink",
                    )}
                  >
                    {item.label}
                  </button>
                );
              })}
            </div>

            <div className="grid gap-3.5 sm:grid-cols-2">
              <label className="flex flex-col gap-1.5">
                <span className="text-small font-medium text-ink">
                  {zh ? "你的称呼" : "Your name"} <span className="text-terra">*</span>
                </span>
                <Input
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={zh ? "如：张明" : "e.g. Alex Chen"}
                  required
                />
              </label>

              <label className="flex flex-col gap-1.5">
                <span className="text-small font-medium text-ink">{zh ? "公司 / 团队" : "Organization"}</span>
                <Input
                  value={organization}
                  onChange={(e) => setOrganization(e.target.value)}
                  placeholder={zh ? "选填" : "Optional"}
                />
              </label>
            </div>

            <label className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink">
                {zh ? "联系邮箱或微信" : "Email or contact"} <span className="text-terra">*</span>
              </span>
              <Input
                value={contact}
                onChange={(e) => setContact(e.target.value)}
                placeholder={zh ? "you@company.com" : "you@company.com"}
                required
              />
            </label>

            <label className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink">
                {zh ? "需求或合作场景" : "How can we help?"} <span className="text-terra">*</span>
              </span>
              <Textarea
                rows={4}
                value={message}
                onChange={(e) => setMessage(e.target.value)}
                placeholder={
                  zh
                    ? "简单说明团队规模、部署场景或希望合作的事项…"
                    : "Share your deployment scale, licensing needs, or partnership idea…"
                }
                required
              />
            </label>

            {error ? (
              <div role="alert" className="rounded-lg border border-err-line bg-err-bg px-3 py-2 text-small text-err">
                {error}
              </div>
            ) : null}

            {submitted ? (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-ok-line bg-ok-bg px-3.5 py-2.5 text-small text-ink">
                <span className="inline-flex items-center gap-2 font-medium text-ok">
                  <Check className="size-4 shrink-0" aria-hidden="true" />
                  {zh ? `已唤起邮件客户端发送至 ${SITE_EMAIL}` : `Mail client opened for ${SITE_EMAIL}`}
                </span>
                <button
                  type="button"
                  onClick={() => void handleCopySummary()}
                  className="font-medium text-brand-soft underline underline-offset-4 hover:text-ink"
                >
                  {zh ? "改用网页邮箱？复制表单内容" : "Using webmail? Copy details"}
                </button>
              </div>
            ) : null}

            <div className="flex flex-wrap items-center gap-2.5 pt-1">
              <Button type="submit" variant="primary" size="lg" className="rounded-pill px-5">
                <Send className="size-4" aria-hidden="true" />
                {zh ? "发送合作意向" : "Send Inquiry"}
              </Button>
              <Button
                type="button"
                variant="outline"
                size="lg"
                className="rounded-pill px-4"
                onClick={() => void handleCopySummary()}
              >
                {copiedPayload ? (
                  <Check className="size-4 text-ok" aria-hidden="true" />
                ) : (
                  <Copy className="size-4" aria-hidden="true" />
                )}
                {copiedPayload ? (zh ? "已复制内容" : "Copied") : zh ? "复制表单内容" : "Copy Details"}
              </Button>
            </div>
          </form>
        </div>
      </div>
    </section>
  );
}
