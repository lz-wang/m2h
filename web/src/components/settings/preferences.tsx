import type { LucideIcon } from "lucide-react";
import {
  accountThemeOptions,
  documentWidths,
} from "@/components/reader-preferences";
import type { PreviewState } from "@/use-preview";
import { useAnnotationPreferences } from "./annotation-preferences";

export type ReaderPreferences = Pick<
  PreviewState,
  "mode" | "width" | "setMode" | "setWidth"
>;

function Choices<T extends string>({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: { value: T; label: string; icon: LucideIcon }[];
  value: T;
  onChange(this: void, value: T): void;
}) {
  return (
    <fieldset className="min-w-0">
      <legend className="mb-2 text-sm font-medium">{label}</legend>
      <div className="bg-muted grid grid-cols-3 gap-1 rounded-lg p-1">
        {options.map(({ value: option, label: caption, icon: Icon }) => (
          <label
            key={option}
            className="text-muted-foreground has-checked:bg-background has-checked:text-foreground has-checked:shadow-sm has-focus-visible:ring-ring flex cursor-pointer flex-col items-center justify-center gap-1 rounded-md py-2 text-xs has-focus-visible:ring-2 sm:flex-row sm:gap-2 sm:text-sm"
          >
            <input
              className="sr-only"
              type="radio"
              name={label}
              checked={value === option}
              onChange={() => onChange(option)}
            />
            <Icon className="size-4" aria-hidden="true" />
            {caption}
          </label>
        ))}
      </div>
    </fieldset>
  );
}

function AnnotationStyle() {
  const { hideInvalid, update } = useAnnotationPreferences();
  return (
    <section className="space-y-4 border-t pt-5">
      <h2 className="text-sm font-semibold">标注样式</h2>
      <label className="flex cursor-pointer items-center justify-between gap-3 text-sm">
        默认隐藏已失效的标注
        <input
          type="checkbox"
          className="accent-primary size-4 shrink-0"
          checked={hideInvalid}
          onChange={(event) => update({ hideInvalid: event.target.checked })}
        />
      </label>
    </section>
  );
}

export function Preferences({
  reader,
  annotationsEnabled,
}: {
  reader: ReaderPreferences;
  annotationsEnabled: boolean;
}) {
  return (
    <div className="space-y-5">
      <Choices
        label="页面主题"
        options={accountThemeOptions}
        value={reader.mode}
        onChange={reader.setMode}
      />
      <Choices
        label="正文宽度"
        options={documentWidths}
        value={reader.width}
        onChange={reader.setWidth}
      />
      {annotationsEnabled ? <AnnotationStyle /> : null}
    </div>
  );
}
