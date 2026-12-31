import { Button } from "./ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "./ui/dialog";

export function ManualCopyDialog({
  label,
  value,
  onClose,
  onConfirmReview,
}: {
  label: string;
  value: string;
  onClose(this: void): void;
  onConfirmReview?(this: void): void;
}) {
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        forceBackdrop
        overlayClassName="z-[70]"
        className="z-[71] gap-3 overflow-y-auto p-5 sm:p-6"
      >
        <DialogTitle>复制{label}</DialogTitle>
        <DialogDescription>
          自动复制失败。请选中下方全文，手动复制。
          {onConfirmReview
            ? "内容含临时访问令牌。复制后请确认，否则关闭时将撤销令牌。"
            : null}
        </DialogDescription>
        <textarea
          aria-label={label}
          className="border-border bg-background min-h-40 w-full rounded-md border p-3 font-mono text-sm"
          readOnly
          value={value}
          onFocus={(event) => event.currentTarget.select()}
        />
        {onConfirmReview ? (
          <Button className="self-end" onClick={onConfirmReview}>
            已手动复制
          </Button>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
