import { useState } from "react";
import { Building2, Check, ChevronDown, ExternalLink, FileText, Mail, ShieldCheck, User } from "lucide-react";

import { CopyEmailButton, GITHUB_REPO_URL, SITE_EMAIL } from "@/components/site/SiteChrome";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { useReveal } from "@/hooks/useReveal";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";

interface LicenseTier {
  id: "personal" | "internal" | "commercial";
  title: string;
  badge: string;
  badgeVariant: "ok" | "run";
  icon: React.ReactNode;
  iconBg: string;
  cardTone: string;
  points: string[];
  actionLabel: string;
  actionVariant: "outline" | "accent";
  href?: string;
  docSlug?: string;
}

interface FaqItem {
  id: string;
  question: string;
  answer: string;
}

/** Dedicated licensing overview and interactive FAQ section on the official PodGents website. */
export function LicenseSection({ onRequestLicense }: { onRequestLicense?: () => void }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const [openFaq, setOpenFaq] = useState<string | null>("free-scope");
  const { ref, visible } = useReveal();

  const tiers: LicenseTier[] = [
    {
      id: "personal",
      title: zh ? "个人使用" : "Personal Use",
      badge: zh ? "免费" : "Free",
      badgeVariant: "ok",
      icon: <User className="size-4.5 text-brand-500" aria-hidden="true" />,
      iconBg: "bg-sage-100",
      cardTone: "border border-line bg-surface-2 hover:border-line-2 hover:bg-surface",
      points: zh
        ? [
            "个人设备或私有服务器自部署",
            "学习研究与非商业个人项目",
            "自由修改源码与扩展工作流",
          ]
        : [
            "Self-host on personal devices or servers",
            "Learning, research, and personal projects",
            "Modify source code and extend workflows",
          ],
      actionLabel: zh ? "3 分钟开始" : "Quick Start",
      actionVariant: "outline",
      docSlug: "quickstart",
    },
    {
      id: "internal",
      title: zh ? "组织内部使用" : "Internal Organization",
      badge: zh ? "免费" : "Free",
      badgeVariant: "ok",
      icon: <Building2 className="size-4.5 text-ok" aria-hidden="true" />,
      iconBg: "bg-ok-bg",
      cardTone: "border border-line bg-surface-2 hover:border-line-2 hover:bg-surface",
      points: zh
        ? [
            "企业、团队或高校内网私有化部署",
            "内部研发协作、CI/CD 与运维管理",
            "保留 PodGents 版权与品牌标识",
          ]
        : [
            "Private deployment for teams & enterprises",
            "Internal engineering, CI/CD, and ops",
            "Retain PodGents copyright & brand notices",
          ],
      actionLabel: zh ? "自部署指南" : "Self-Hosting Guide",
      actionVariant: "outline",
      docSlug: "self-hosting",
    },
    {
      id: "commercial",
      title: zh ? "商业化使用" : "Commercial Use",
      badge: zh ? "需授权" : "Licensed",
      badgeVariant: "run",
      icon: <ShieldCheck className="size-4.5 text-terra" aria-hidden="true" />,
      iconBg: "bg-terra-100",
      cardTone: "border border-terra-200 bg-terra-50 hover:border-terra",
      points: zh
        ? [
            "对外提供托管或公有云 SaaS 服务",
            "商业软件集成、OEM 贴牌或付费交付",
            "移除或定制界面品牌 Logo 与版权信息",
          ]
        : [
            "Hosted, managed, or multi-tenant SaaS",
            "Commercial OEM, resale, or paid delivery",
            "White-labeling or removing brand notices",
          ],
      actionLabel: zh ? "申请商业授权" : "Request License",
      actionVariant: "accent",
      href: `mailto:${SITE_EMAIL}?subject=${encodeURIComponent("PodGents Commercial License Inquiry")}`,
    },
  ];

  const faqs: FaqItem[] = zh
    ? [
        {
          id: "free-scope",
          question: "个人和企业内部使用 PodGents 需要付费或申请授权吗？",
          answer:
            "不需要。PodGents 采用 Apache License 2.0 + 自有附加协议：个人开发者以及各类企业、机构在自身内部环境部署并使用 PodGents（用于内部研发协作、自动化构建与运维管理），均可免费使用且无需额外商业授权。",
        },
        {
          id: "commercial-boundary",
          question: "哪些使用方式属于“商用”并需要获取官方授权？",
          answer:
            "以下三种情形需提前获取书面商业授权：1）基于 PodGents 向外部第三方提供托管、多租户或付费 SaaS 云服务；2）将 PodGents 打包进商业产品进行转售、OEM 贴牌或商业项目交付；3）移除、隐藏或篡改源码、CLI、桌面端或界面中的 PodGents 商标、Logo 与版权声明。",
        },
        {
          id: "multi-team-internal",
          question: "公司内部为多个研发部门统一部署 PodGents 并划分多个工作空间，算违规吗？",
          answer:
            "不算。只要访问对象仅限贵司（及其关联实体）内部成员与内部业务流程，不面向外部客户收费或对外开放服务，即使创建多个工作空间或接入多台构建机，仍属于允许的“组织内部使用”范畴。",
        },
        {
          id: "modify-and-brand",
          question: "组织内部使用时可以二次开发吗？能不能去掉页面上的 PodGents 标识？",
          answer:
            "可以针对内部需求自由修改源码、新增 CLI 适配器或调整工作流。但无论个人还是组织内部使用，都必须保留源码与控制台界面中的 PodGents 版权与品牌标识；如需去除标识或进行白标定制，需申请商业授权。",
        },
        {
          id: "apache-relation",
          question: "为什么是“Apache 2.0 + 自有协议”，两者冲突时以哪份为准？",
          answer:
            "PodGents 保留 Apache License 2.0 的专利授权、免责声明、责任限制等成熟基础条款，同时通过自有附加协议明确“个人与组织内部免费、商业化需授权”的边界。附加条款与 Apache 2.0 存在冲突时，以附加条款为准。",
        },
        {
          id: "how-to-license",
          question: "如何申请商业授权或咨询企业版支持方案？",
          answer: `请发送邮件至 ${SITE_EMAIL}，简要说明贵司名称、使用场景（SaaS 运营 / 商业交付 / 白标定制）与预计规模，我们会在 1–2 个工作日内与您对接授权方案。`,
        },
      ]
    : [
        {
          id: "free-scope",
          question: "Is PodGents free for personal and internal company use?",
          answer:
            "Yes. Under Apache License 2.0 + PodGents Additional Conditions, individuals and organizations (including commercial enterprises) can self-host, modify, and use PodGents free of charge for personal projects or internal R&D, CI/CD, and operations.",
        },
        {
          id: "commercial-boundary",
          question: "What counts as commercial use requiring a commercial license?",
          answer:
            "Written commercial authorization is required if you: (1) offer PodGents to external third parties as a hosted, managed, or multi-tenant SaaS; (2) bundle, resell, white-label, or commercially deliver PodGents to external customers; or (3) remove, obscure, or alter PodGents logos, trademarks, or copyright notices.",
        },
        {
          id: "multi-team-internal",
          question: "Can our company host one PodGents instance with multiple workspaces for internal teams?",
          answer:
            "Yes. Hosting PodGents across multiple internal departments, workspaces, and build machines for your own organization's staff and workflows is completely covered under Internal Organizational Use.",
        },
        {
          id: "modify-and-brand",
          question: "Can we modify the source code internally or remove PodGents branding?",
          answer:
            "You are free to customize the source code for your internal needs. However, all copyright notices, trademarks, and PodGents UI branding must remain intact unless you hold a Commercial License authorizing white-labeling.",
        },
        {
          id: "apache-relation",
          question: "How do Apache 2.0 and the PodGents Additional Conditions work together?",
          answer:
            "PodGents builds on the standard Apache License 2.0 for patent grants, warranties, and liability terms, while the Additional Conditions define the boundary between free internal use and licensed commercial offerings. Where terms conflict, the Additional Conditions prevail.",
        },
        {
          id: "how-to-license",
          question: "How do we request a commercial license or enterprise support?",
          answer: `Send an email to ${SITE_EMAIL} with your organization name, intended commercial use case (SaaS, OEM/resale, or white-labeling), and deployment scale. Our team will respond within 1–2 business days.`,
        },
      ];

  return (
    <section id="license" className="scroll-mt-20 py-20 desk:py-28">
      <div
        ref={ref}
        className={cn(
          "mx-auto max-w-[1200px] px-4 transition-all duration-700 ease-ease desk:px-6",
          visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        <div className="flex flex-col justify-between gap-6 desk:flex-row desk:items-end">
          <div className="max-w-[600px]">
            <h2 className="m-0 text-[28px] font-bold leading-[1.18] tracking-[-0.025em] text-ink desk:text-[38px]">
              {zh ? "个人与内部免费使用，商用需授权" : "Free for personal & internal use. Licensed for commercial."}
            </h2>
            <p className="m-0 mt-3 text-[15.5px] leading-[1.7] text-ink-2">
              {zh
                ? "基于 Apache-2.0 与 PodGents 自有附加协议，清晰界定自用与商业化边界。"
                : "Licensed under Apache-2.0 with PodGents Additional Conditions for clear commercial boundaries."}
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2.5">
            <Button variant="default" size="default" className="rounded-pill px-4" asChild>
              <a href={`${GITHUB_REPO_URL}/blob/main/LICENSE`} target="_blank" rel="noopener noreferrer">
                <ExternalLink className="size-3.5" aria-hidden="true" />
                {zh ? "查看 LICENSE 原文" : "View LICENSE"}
              </a>
            </Button>
            <Button variant="outline" size="default" className="rounded-pill px-4" onClick={() => navigate("docs/licensing")}>
              <FileText className="size-3.5" aria-hidden="true" />
              {zh ? "许可协议文档" : "Licensing Docs"}
            </Button>
          </div>
        </div>

        {/* 3-Tier Comparison Grid */}
        <div className="mt-10 grid gap-5 desk:grid-cols-3">
          {tiers.map((tier) => (
            <div
              key={tier.id}
              className={cn(
                "flex flex-col justify-between gap-6 rounded-[20px] p-6 transition-all duration-300 hover:-translate-y-0.5 hover:shadow",
                tier.cardTone,
              )}
            >
              <div>
                <div className="flex items-center justify-between gap-3">
                  <div className="flex items-center gap-3">
                    <div className={cn("inline-flex size-9 shrink-0 items-center justify-center rounded-lg", tier.iconBg)}>
                      {tier.icon}
                    </div>
                    <h3 className="m-0 text-title-lg font-bold text-ink">{tier.title}</h3>
                  </div>
                  <Badge variant={tier.badgeVariant} size="sm">
                    {tier.badge}
                  </Badge>
                </div>

                <ul className="m-0 mt-5 flex list-none flex-col gap-2.5 p-0">
                  {tier.points.map((point) => (
                    <li key={point} className="flex items-start gap-2.5 text-body text-ink-2">
                      <Check
                        className={cn(
                          "mt-0.5 size-4 shrink-0",
                          tier.id === "commercial" ? "text-terra" : "text-ok",
                        )}
                        aria-hidden="true"
                      />
                      <span>{point}</span>
                    </li>
                  ))}
                </ul>
              </div>

              {tier.href ? (
                onRequestLicense ? (
                  <Button
                    variant={tier.actionVariant}
                    size="default"
                    className="w-full rounded-pill"
                    onClick={onRequestLicense}
                  >
                    <Mail className="size-3.5" aria-hidden="true" />
                    {tier.actionLabel}
                  </Button>
                ) : (
                  <Button variant={tier.actionVariant} size="default" className="w-full rounded-pill" asChild>
                    <a href={tier.href}>
                      <Mail className="size-3.5" aria-hidden="true" />
                      {tier.actionLabel}
                    </a>
                  </Button>
                )
              ) : (
                <Button
                  variant={tier.actionVariant}
                  size="default"
                  className="w-full rounded-pill"
                  onClick={() => navigate(`docs/${tier.docSlug}`)}
                >
                  {tier.actionLabel}
                </Button>
              )}
            </div>
          ))}
        </div>

        {/* Dedicated Open FAQ */}
        <div id="faq" className="mt-16 scroll-mt-24 border-t border-line pt-14 desk:mt-20 desk:pt-16">
          <div className="grid gap-10 desk:grid-cols-[0.78fr_1.45fr] desk:items-start desk:gap-14">
            <div className="flex flex-col gap-3 desk:sticky desk:top-24">
              <h3 className="m-0 text-[24px] font-bold leading-[1.22] tracking-[-0.02em] text-ink desk:text-[30px]">
                {zh ? "常见问题 FAQ" : "Licensing FAQ"}
              </h3>
              <p className="m-0 text-body leading-[1.7] text-ink-2">
                {zh
                  ? "围绕个人自用、组织内网部署及商业授权的常见疑问解答。"
                  : "Answers on personal use, internal corporate hosting, and commercial authorization."}
              </p>
              <div className="flex flex-wrap items-center gap-2 pt-2">
                <Button variant="outline" size="sm" className="rounded-pill px-3.5" asChild>
                  <a href={`mailto:${SITE_EMAIL}`}>
                    <Mail className="size-3.5" aria-hidden="true" />
                    {SITE_EMAIL}
                  </a>
                </Button>
                <CopyEmailButton />
              </div>
            </div>

            <div className="divide-y divide-line">
              {faqs.map((item) => {
                const isOpen = openFaq === item.id;
                return (
                  <Collapsible
                    key={item.id}
                    open={isOpen}
                    onOpenChange={(next) => setOpenFaq(next ? item.id : null)}
                  >
                    <CollapsibleTrigger asChild>
                      <button
                        type="button"
                        className="flex w-full items-center justify-between gap-4 py-5 text-left transition-colors duration-150 hover:text-brand-soft focus-visible:outline-none focus-visible:shadow-ring-inset"
                      >
                        <span className="text-[15px] font-semibold text-ink">{item.question}</span>
                        <ChevronDown
                          className={cn(
                            "size-4 shrink-0 text-ink-3 transition-transform duration-200 ease-ease",
                            isOpen ? "rotate-180 text-ink" : "",
                          )}
                          aria-hidden="true"
                        />
                      </button>
                    </CollapsibleTrigger>
                    <CollapsibleContent forceMount asChild>
                      <div
                        className={cn(
                          "grid transition-[grid-template-rows,opacity] duration-200 ease-ease",
                          isOpen ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0",
                        )}
                      >
                        <div className={cn("overflow-hidden", !isOpen && "invisible")}>
                          <p className="m-0 pb-5 text-body leading-[1.75] text-ink-2">{item.answer}</p>
                        </div>
                      </div>
                    </CollapsibleContent>
                  </Collapsible>
                );
              })}
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
