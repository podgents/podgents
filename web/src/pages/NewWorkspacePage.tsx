import { useState, type FormEvent, type ReactNode } from "react";
import { ArrowLeft, Plus } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { LogoMark } from "@/components/brand/Logo";
import { Gent } from "@/components/gent/Gent";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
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
      <Centered>
        <Gent expression="sleepy" className="mx-auto w-16" />
        <h1 className="m-0 mt-3 text-heading font-bold text-ink">{t("newWorkspace.title")}</h1>
        <p className="m-0 mt-2 text-body text-ink-3">{t("newWorkspace.loginFirst")}</p>
        <Button variant="primary" size="lg" className="mt-4 w-full" onClick={() => navigate("login")}>
          {t("login.submit")}
        </Button>
      </Centered>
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
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Centered>
      <div className="mb-3 flex items-center gap-2">
        <LogoMark className="h-6 w-6" />
        <span className="text-body font-semibold text-ink">{t("app.name")}</span>
      </div>
      <Gent expression="happy" className="mx-auto w-16" />
      <h1 className="m-0 mt-3 text-heading font-bold text-ink">{t("newWorkspace.title")}</h1>
      <p className="m-0 mt-2 text-body leading-relaxed text-ink-3">{t("newWorkspace.body")}</p>

      <form onSubmit={submit} className="mt-4 flex flex-col gap-3 text-left">
        <FormField
          label={t("newWorkspace.name")}
          htmlFor="workspace-name"
          error={invalid ? t("newWorkspace.nameRequired") : undefined}
        >
          <Input
            id="workspace-name"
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
        <Button type="submit" variant="primary" size="lg" className="w-full" disabled={submittingVisible}>
          {submittingVisible ? <MosaicSpinner size={14} /> : <Plus className="ic" aria-hidden="true" />}
          {submittingVisible ? t("newWorkspace.submitting") : t("newWorkspace.submit")}
        </Button>
      </form>

      {session.workspaces.length > 0 ? (
        <button
          type="button"
          onClick={() => navigate("topics")}
          className="mt-4 inline-flex items-center gap-1.5 text-small text-ink-3 hover:text-ink"
        >
          <ArrowLeft className="ic h-3.5 w-3.5" aria-hidden="true" />
          {t("nav.topics")}
        </button>
      ) : null}
    </Centered>
  );
}

function Centered({ children }: { children: ReactNode }) {
  return (
    <div className="grid min-h-screen place-items-center bg-bg px-5 py-10">
      <Card className="w-full max-w-[420px] animate-pop px-7 py-8 text-center">{children}</Card>
    </div>
  );
}
