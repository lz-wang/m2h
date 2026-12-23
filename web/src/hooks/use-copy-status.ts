import { useCallback, useEffect, useRef, useState } from "react";

export function useCopyStatus() {
  const [copyStatus, setCopyStatus] = useState<string | null>(null);
  const copyStatusTimer = useRef(0);
  const announceCopyStatus = useCallback((message: string) => {
    setCopyStatus(message);
    window.clearTimeout(copyStatusTimer.current);
    copyStatusTimer.current = window.setTimeout(() => {
      setCopyStatus(null);
    }, 2_000);
  }, []);
  useEffect(
    () => () => {
      window.clearTimeout(copyStatusTimer.current);
    },
    [],
  );
  return { copyStatus, announceCopyStatus };
}
