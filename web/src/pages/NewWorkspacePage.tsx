import { useState, type FormEvent } from "react";
import { ArrowLeft, Plus } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AuthCardHeader, AuthCenteredShell, asAuthFailure } from "@/components/auth/AuthShell";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";

/**
 * Creates a workspace; the creator becomes its owner.
 *
 * - Signed out: explains that sign-in is required instead of showing a dead button.
 * - Signed in without a workspace: this is the landing page.
 * - With a workspace you can still create another and switch straight into it.
 */
export function NewWorkspacePage() {
  const { t } = useI18n();
  const session = useSession();
  const [name, setName] = useState("");
  const [submitting, setSubmitting] = useState(false);
  // Minimum visible time for the submit spinner.
  const submittingVisible = useMinimumVisible(submitting, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [invalid, setInvalid] = useState(false);

  if (session.status !== "authenticated") {
    return (
      <AuthCenteredShell>
        <div className="flex flex-col gap-5">
          <AuthCardHeader title={t("newWorkspace.title")} expression="sleepy" />
          <p className="m-0 text-body text-ink-3">{t("newWorkspace.loginFirst")}</p>
          <Button variant="primary" size="lg" className="h-11 w-full rounded-[10px]" onClick={() => navigate("login")}>
            {t("login.submit")}
          </Button>
        </div>
      </AuthCenteredShell>
    );
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (submitting) return;
    const value = name.trim();
    if (!value) {
      setInvalid(true);
      return;
    }
    setInvalid(false);
    setFailure(null);
    setSubmitting(true);
    try {
      await session.createWorkspace(value);
      navigate("welcome");
    } catch (error) {
      setFailure(asAuthFailure(error));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <AuthCenteredShell
      footer={
        session.workspaces.length > 0 ? (
          <button
            type="button"
            onClick={() => navigate("topics")}
            className="inline-flex items-center gap-1.5 rounded-pill px-3 py-1 text-small text-ink-3 transition-colors hover:bg-surface-2 hover:text-ink"
          >
            <ArrowLeft className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("nav.topics")}
          </button>
        ) : null
      }
    >
      <div className="flex flex-col gap-5">
        <AuthCardHeader
          title={t("newWorkspace.title")}
          expression={submittingVisible ? "thinking" : failure || invalid ? "worried" : "happy"}
        />

        <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
          <FormField
            label={t("newWorkspace.name")}
            htmlFor="workspace-name"
            error={invalid ? t("newWorkspace.nameRequired") : undefined}
          >
            <Input
              id="workspace-name"
              className="h-11"
              value={name}
              maxLength={80}
              autoFocus
              placeholder={t("newWorkspace.namePlaceholder")}
              onChange={(event) => {
                setName(event.target.value);
                setInvalid(false);
              }}
              aria-invalid={invalid}
            />
          </FormField>
          {failure ? <ErrorNotice failure={failure} /> : null}
          <Button type="submit" variant="primary" size="lg" className="h-11 w-full rounded-[10px]" disabled={submittingVisible}>
            {submittingVisible ? <MosaicSpinner size={14} /> : <Plus className="ic" aria-hidden="true" />}
            {submittingVisible ? t("newWorkspace.submitting") : t("newWorkspace.submit")}
          </Button>
        </form>
      </div>
    </AuthCenteredShell>
  );
}
