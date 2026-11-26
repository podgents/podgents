import { useEffect, useState, type FormEvent } from "react";
import { Send } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { requestPasswordReset } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";

export interface ForgotPasswordDialogProps {
  open: boolean;
  onClose: () => void;
  baseUrl: string;
}

/**
 * Password reset: `POST /auth/password/forgot`.
 * When email delivery is not configured, reports the missing config
 * (`unsupported` + `email_not_configured`) instead of faking "sent";
 * accepted requests don't reveal whether the email exists.
 */
export function ForgotPasswordDialog({ open, onClose, baseUrl }: ForgotPasswordDialogProps) {
  const { t } = useI18n();
  const [email, setEmail] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [sent, setSent] = useState(false);
  const [noMail, setNoMail] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  // Minimum time the submit spinner stays visible.
  const submittingVisible = useMinimumVisible(submitting, MIN_ACTION_MS);

  useEffect(() => {
    if (!open) return;
    setSent(false);
    setNoMail(false);
    setFailure(null);
  }, [open]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (submitting || !email.trim()) return;
    setSubmitting(true);
    setFailure(null);
    setSent(false);
    setNoMail(false);
    try {
      await requestPasswordReset({ baseUrl }, email.trim());
      setSent(true);
    } catch (error) {
      if (error instanceof ApiFailure && error.code === "unsupported" && error.details.reason === "email_not_configured") {
        setNoMail(true);
      } else {
        setFailure(
          error instanceof ApiFailure
            ? error
            : new ApiFailure({
                code: "internal_error",
                message_key: "error.internal_error",
                retryable: true,
                schema_version: "v1",
                details: {},
              }),
        );
      }
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Modal open={open} onClose={onClose} parent={t("nav.settings")} title={t("login.forgotTitle")}>
      <form className="flex flex-col gap-3.5" onSubmit={submit}>
        <p className="m-0 text-small text-ink-3">{t("login.forgotBody")}</p>
        <FormField label={t("login.email")} htmlFor="forgot-email">
          <Input
            id="forgot-email"
            type="email"
            inputMode="email"
            autoComplete="email"
            value={email}
            onChange={(event) => setEmail(event.target.value)}
            aria-invalid={Boolean(failure)}
          />
        </FormField>

        {sent ? <p className="m-0 rounded-lg bg-ok-bg px-3 py-2 text-small text-ok">{t("login.forgotSent")}</p> : null}
        {noMail ? <p className="m-0 rounded-lg bg-warn-bg px-3 py-2 text-small text-warn">{t("login.forgotNoMail")}</p> : null}
        {failure ? <ErrorNotice failure={failure} /> : null}

        <div className="flex justify-end gap-2">
          <Button type="button" onClick={onClose}>
            {t("common.close")}
          </Button>
          <Button type="submit" variant="primary" disabled={submittingVisible}>
            {submittingVisible ? <MosaicSpinner size={14} /> : <Send className="ic" aria-hidden="true" />}
            {t("login.forgotSubmit")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
