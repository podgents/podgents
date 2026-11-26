import { useState } from "react";
import { Send, Trash2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { AgentDelegationStage, useAgentDelegation } from "@/components/create/delegation";
import { AgentFillBack, AgentFillEntry } from "@/components/agents/AgentPicker";
import { FormField } from "@/components/ui/form-field";
import { FormHero, HeroInput } from "@/components/ui/form-hero";
import { Modal } from "@/components/ui/modal";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import type { ClientConfig } from "@/lib/api";
import { createSkill, updateSkill, type Skill } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";

/**
 * Shared form for creating and editing skills.
 *
 * Manual creation and post-import editing share this entry: saving always produces a new version,
 * and agents already bound to a skill keep their original version.
 * Deletion is confirmed by the caller, so the form carries no second confirmation state.
 */
export function SkillDialog({
  config,
  skill,
  onClose,
  onSaved,
  onDelete,
}: {
  config: ClientConfig;
  skill: Skill | null;
  onClose: () => void;
  onSaved: (skill: Skill) => void;
  onDelete: (skill: Skill) => void;
}) {
  const { t } = useI18n();
  const [name, setName] = useState(skill?.name ?? "");
  const [description, setDescription] = useState(skill?.description ?? "");
  const [content, setContent] = useState(skill?.content ?? "");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  // Minimum display time for the save spinner.
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);
  const error = name.trim() ? (content.trim() ? null : t("agent.skills.contentRequired")) : t("agent.skills.nameRequired");
  // Or just describe the skill needed: pick an agent, then hand it a brief.
  const delegation = useAgentDelegation();

  const save = async () => {
    if (error || !config.workspaceId) return;
    setBusy(true);
    setFailure(null);
    try {
      const saved = skill
        ? await updateSkill(
            config,
            config.workspaceId,
            skill.id,
            { name: name.trim(), description: description.trim(), content },
            skill.version,
          )
        : await createSkill(config, config.workspaceId, {
            name: name.trim(),
            description: description.trim(),
            content,
          });
      onSaved(saved);
    } catch (error_) {
      setFailure(error_ instanceof ApiFailure ? error_ : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open
      onClose={onClose}
      parent={t("agent.skills.title")}
      title={t(skill ? "agent.skills.editTitle" : "agent.skills.createTitle")}
      description={skill ? t("agent.skills.editHint") : t("agent.skills.createHint")}
      headerAction={
        delegation.stage === "manual" ? (
          <AgentFillEntry
            onClick={delegation.openPicker}
            disabled={busy}
            label={skill ? t("create.agentEditEntry") : undefined}
          />
        ) : (
          <AgentFillBack onClick={delegation.backToManual} disabled={delegation.busy} />
        )
      }
      footer={
        <>
          {skill && !skill.is_builtin ? (
            <Button variant="danger" className="mr-auto" onClick={() => onDelete(skill)} disabled={busyVisible}>
              <Trash2 className="ic" aria-hidden="true" />
              {t("common.delete")}
            </Button>
          ) : null}
          <Button onClick={onClose} disabled={busyVisible}>
            {t("common.cancel")}
          </Button>
          {delegation.stage === "brief" ? (
            <Button
              variant="primary"
              disabled={!delegation.ready || delegation.busy}
              onClick={() =>
                void delegation.submit({
                  kind: "skill",
                    editing: Boolean(skill),
                  title: name.trim() ? `${t("agent.skills.createTitle")}：${name.trim()}` : t("agent.skills.createTitle"),
                  fields: [
                    { label: t("agent.skills.name"), value: name },
                    { label: t("agent.skills.description"), value: description.slice(0, 200) },
                  ],
                }).then(onClose)
              }
            >
              <Send className="ic" aria-hidden="true" />
              {t("create.submit")}
            </Button>
          ) : delegation.stage === "pick" ? null : (
            <Button variant="primary" onClick={() => void save()} disabled={busyVisible || Boolean(error)}>
              {busyVisible ? <MosaicSpinner size={14} /> : null}
              {t("common.save")}
            </Button>
          )}
        </>
      }
    >
      <div className="flex flex-col gap-5">
        {delegation.stage !== "manual" ? (
          <AgentDelegationStage state={delegation} />
        ) : (
          <>
        <FormHero>
          <FormField label={t("agent.skills.name")} htmlFor="skill-name" labelHidden required className="gap-1">
            <HeroInput
              id="skill-name"
              value={name}
              maxLength={80}
              disabled={Boolean(skill?.is_builtin)}
              aria-label={t("agent.skills.name")}
              placeholder={t("agent.skills.namePlaceholder")}
              onChange={(event) => setName(event.target.value)}
            />
          </FormField>
          <div className="mt-2 border-t border-line-soft pt-2">
            <HeroInput
              id="skill-description"
              className="text-base font-normal"
              value={description}
              maxLength={500}
              aria-label={t("agent.skills.description")}
              placeholder={t("agent.skills.descriptionPlaceholder")}
              onChange={(event) => setDescription(event.target.value)}
            />
          </div>
        </FormHero>
        <FormField
          label={t("agent.skills.content")}
          htmlFor="skill-content"
          hint={skill ? t("agent.skills.contentHint") : undefined}
        >
          <RichTextInput
            id="skill-content"
            rows={12}
            plain
            value={content}
            maxLength={20000}
            onChange={setContent}
            placeholder={t("agent.skills.contentPlaceholder")}
          />
        </FormField>
        {error && name.trim() ? <p className="m-0 text-small text-err">{error}</p> : null}
        {failure ? <ErrorNotice failure={failure} /> : null}
          </>
        )}
      </div>
    </Modal>
  );
}
