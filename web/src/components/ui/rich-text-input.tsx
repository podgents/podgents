import { Maximize2 } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";

import { ComposerToolbar } from "@/components/topics/ComposerToolbar";
import { MarkdownEditor, type MarkdownEditorHandle } from "@/components/ui/markdown-editor";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { applyRichTextAction, type RichTextAction } from "@/lib/richText";

interface EditorProps {
  value: string;
  onChange: (value: string) => void;
  rows: number;
  plain?: boolean;
  frame?: "default" | "none";
  placeholder?: string;
  maxLength?: number;
  disabled?: boolean;
  autoFocus?: boolean;
  id?: string;
  invalid?: boolean;
  ariaLabel?: string;
  spellCheck?: boolean;
  className?: string;
  /** Padding and sizing for the surface; the dialog and the create page pass their own. */
  textareaClassName?: string;
  /** Extra actions on the right of the toolbar (expand, etc.). */
  actions?: ReactNode;
  /** Action overlaid at the bottom-right of the input; monospace inputs don't need an extra row. */
  cornerAction?: ReactNode;
}

function ExpandButton({ label, onClick, disabled }: { label: string; onClick: () => void; disabled?: boolean }) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon"
      className="size-8 text-ink-3 hover:text-ink desk:size-7"
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={onClick}
    >
      <Maximize2 className="ic" aria-hidden="true" />
    </Button>
  );
}

/**
 * Input card with a formatting toolbar.
 *
 * Markdown editors render the source as it is typed (`MarkdownEditor`); `plain` keeps a
 * textarea for code, configuration and certificates, where markers must stay literal.
 */
function EditorField({
  value,
  onChange,
  rows,
  plain = false,
  frame = "default",
  placeholder,
  maxLength,
  disabled,
  autoFocus,
  id,
  invalid,
  ariaLabel,
  spellCheck = true,
  className,
  textareaClassName,
  actions,
  cornerAction,
}: EditorProps) {
  const editorRef = useRef<MarkdownEditorHandle | null>(null);
  const showBar = Boolean(actions) || !plain;
  const minHeight = Math.max(96, rows * 21);

  const apply = (action: RichTextAction) => {
    const editor = editorRef.current;
    if (!editor) return;
    const { start, end } = editor.selection();
    const edit = applyRichTextAction(editor.getMarkdown(), { start, end }, action);
    editor.setMarkdown(edit.value, edit.end);
    editor.focus();
  };

  return (
    <div
      className={cn(
        "flex min-h-0 flex-col overflow-hidden",
        frame === "default" &&
          "rounded-[10px] border border-line-2 bg-surface transition-[border-color,box-shadow] duration-150 focus-within:border-brand-400 focus-within:shadow-ring",
        frame === "default" && invalid && "border-err",
        className,
      )}
    >
      <div className="relative flex min-h-0 flex-1 flex-col">
        {plain ? (
          <textarea
            id={id}
            rows={rows}
            value={value}
            maxLength={maxLength}
            disabled={disabled}
            autoFocus={autoFocus}
            placeholder={placeholder}
            aria-label={ariaLabel}
            aria-invalid={invalid ? true : undefined}
            spellCheck={spellCheck}
            onChange={(event) => onChange(event.target.value)}
            className={cn(
              // Height is adjusted via "expand editor"; no native resize handle.
              "w-full min-w-0 resize-none border-0 bg-transparent px-3 py-2.5 pb-8 font-mono text-[16px] leading-normal text-ink outline-none desk:text-mini",
              "placeholder:text-ink-4 disabled:cursor-not-allowed disabled:opacity-60",
              "max-h-[46dvh] min-h-[72px]",
              textareaClassName,
            )}
          />
        ) : (
          <MarkdownEditor
            ref={editorRef}
            id={id}
            value={value}
            onChange={onChange}
            ariaLabel={ariaLabel}
            placeholder={placeholder}
            maxLength={maxLength}
            disabled={disabled}
            autoFocus={autoFocus}
            spellCheck={spellCheck}
            style={{ minHeight }}
            className={cn(
              "px-3 py-2.5 text-[16px] leading-relaxed desk:text-base",
              "text-ink placeholder:text-ink-4",
              textareaClassName,
            )}
          />
        )}
        {cornerAction && plain ? <div className="absolute bottom-0.5 right-0.5">{cornerAction}</div> : null}
      </div>

      {showBar ? (
        <div className={cn("flex items-center gap-1 px-1.5 py-1", frame !== "none" && "border-t border-line-soft")}>
          {plain ? null : (
            <ComposerToolbar
              onAction={apply}
              className={cn("min-w-0 flex-1", disabled && "pointer-events-none opacity-50")}
            />
          )}
          <div className="ml-auto flex shrink-0 items-center gap-0.5">{actions}</div>
        </div>
      ) : null}
    </div>
  );
}

export interface RichTextInputProps {
  value: string;
  onChange: (value: string) => void;
  id?: string;
  /** Defaults to 5 rows; body inputs no longer crammed into two or three lines. */
  rows?: number;
  placeholder?: string;
  maxLength?: number;
  disabled?: boolean;
  autoFocus?: boolean;
  /** For code/config/certificates: keep monospace, no formatting toolbar. */
  plain?: boolean;
  /**
   * Frame: default adds a border and focus ring; none has no chrome, for use inside
   * main canvases like FormHero (the container owns focus visuals to avoid doubling the ring).
   */
  frame?: "default" | "none";
  expandTitle?: string;
  className?: string;
  textareaClassName?: string;
  invalid?: boolean;
  ariaLabel?: string;
  spellCheck?: boolean;
}

export interface RichTextExpandDialogProps {
  open: boolean;
  value: string;
  title: string;
  plain?: boolean;
  onCancel: () => void;
  onConfirm: (value: string) => void;
}

/** Expand editor: the same editor fills the screen and writes back once confirmed. */
export function RichTextExpandDialog({ open, value, title, plain, onCancel, onConfirm }: RichTextExpandDialogProps) {
  const { t } = useI18n();
  const [draft, setDraft] = useState(value);

  useEffect(() => {
    if (open) setDraft(value);
  }, [open, value]);

  return (
    <Modal
      open={open}
      onClose={onCancel}
      title={title}
      size="wide"
      className="max-w-[1040px]"
      footer={
        <>
          <Button onClick={onCancel}>{t("common.cancel")}</Button>
          <Button variant="primary" onClick={() => onConfirm(draft)}>
            {t("common.done")}
          </Button>
        </>
      }
    >
      <EditorField
        value={draft}
        onChange={setDraft}
        rows={10}
        plain={plain}
        autoFocus
        ariaLabel={title}
        className="min-h-0 flex-1"
        textareaClassName={plain ? "h-[min(56dvh,640px)] max-h-none" : undefined}
      />
    </Modal>
  );
}

/**
 * Rich text input: a Markdown editor that renders as you type, plus a formatting toolbar and an expand dialog.
 *
 * The value stays plain Markdown and is submitted directly as the message/description; `plain` is for
 * code, config, and certificates — monospace and expand only, no formatting toolbar.
 */
export function RichTextInput({
  value,
  onChange,
  id,
  rows = 5,
  placeholder,
  maxLength,
  disabled,
  autoFocus,
  plain = false,
  frame = "default",
  expandTitle,
  className,
  textareaClassName,
  invalid,
  ariaLabel,
  spellCheck,
}: RichTextInputProps) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const title = expandTitle ?? t("richText.expand");
  const open = () => setExpanded(true);
  const expand = <ExpandButton label={title} onClick={open} disabled={disabled} />;

  return (
    <>
      <EditorField
        value={value}
        onChange={onChange}
        rows={rows}
        plain={plain}
        frame={frame}
        placeholder={placeholder}
        maxLength={maxLength}
        disabled={disabled}
        autoFocus={autoFocus}
        id={id}
        invalid={invalid}
        ariaLabel={ariaLabel}
        spellCheck={spellCheck}
        className={className}
        textareaClassName={textareaClassName}
        cornerAction={plain ? expand : undefined}
        actions={plain ? undefined : expand}
      />
      <RichTextExpandDialog
        open={expanded}
        value={value}
        title={title}
        plain={plain}
        onCancel={() => setExpanded(false)}
        onConfirm={(next) => {
          onChange(next);
          setExpanded(false);
        }}
      />
    </>
  );
}
