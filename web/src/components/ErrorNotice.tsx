import { AlertTriangle, RotateCcw } from "lucide-react";

import { ApiFailure } from "@/lib/errors";
import { useI18n, type Translate } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { cn } from "@/lib/cn";
import { Alert, AlertDescription, AlertTitle } from "./ui/alert";
import { Button } from "./ui/button";

/**
 * Error presentation: the localized title says what failed, one line says why, and the
 * retry button sits on the right. The stable error code stays as muted diagnostics on the
 * title row so support can quote it without the row competing with the message.
 */
export function describeFailure(failure: ApiFailure, t: Translate): { title: string; phase?: string } {
  const phase = failure.phase;
  if (failure.code === "unsupported" && phase) {
    return { title: t("error.not_implemented"), phase };
  }
  return { title: t(failure.messageKey) };
}

export interface ErrorNoticeProps {
  failure: ApiFailure;
  onRetry?: () => void;
  className?: string;
}

export function ErrorNotice({ failure, onRetry, className }: ErrorNoticeProps) {
  const { t } = useI18n();
  const { title, phase } = describeFailure(failure, t);
  const reasonKey = errorReasonKey(failure.code, failure.details.reason);

  return (
    <Alert variant="destructive" className={cn("items-start py-2", className)}>
      <AlertTriangle className="ic mt-0.5 text-err" aria-hidden="true" />
      <div className="min-w-0 flex-1">
        <AlertTitle className="flex min-w-0 items-baseline gap-1.5">
          <span className="min-w-0 truncate">{title}</span>
          <span className="flex-none font-mono text-micro font-normal text-ink-2">
            {failure.code}
            {phase ? ` · ${t("error.phase", { phase })}` : ""}
          </span>
        </AlertTitle>
        {reasonKey ? <AlertDescription className="mt-0.5">{t(reasonKey)}</AlertDescription> : null}
      </div>
      {onRetry && failure.retryable ? (
        <Button size="sm" onClick={onRetry} className="flex-none">
          <RotateCcw className="ic" aria-hidden="true" />
          {t("error.retry")}
        </Button>
      ) : null}
    </Alert>
  );
}
