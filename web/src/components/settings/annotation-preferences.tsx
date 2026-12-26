import { createContext, type ReactNode, useContext, useState } from "react";
import { ANNOTATION_COLORS, type AnnotationColor } from "@/api";

interface Preferences {
  hideInvalid: boolean;
  lastColor?: AnnotationColor;
}
const defaults: Preferences = { hideInvalid: false };
const Context = createContext<
  Preferences & { update(this: void, change: Partial<Preferences>): void }
>({ ...defaults, update: () => {} });
export function useAnnotationPreferences() {
  return useContext(Context);
}

function read(key: string): Preferences {
  try {
    const value = JSON.parse(window.localStorage.getItem(key) ?? "{}");
    return {
      hideInvalid: value?.hideInvalid === true,
      lastColor: ANNOTATION_COLORS.find((color) => color === value?.lastColor),
    };
  } catch {
    return defaults;
  }
}

export function AnnotationPreferencesProvider({
  account,
  children,
}: {
  account: string;
  children: ReactNode;
}) {
  const key = `m2h.annotation.preferences.${account}`;
  const [preferences, setPreferences] = useState(() => read(key));
  function update(change: Partial<Preferences>) {
    const next = { ...preferences, ...change };
    setPreferences(next);
    try {
      window.localStorage.setItem(key, JSON.stringify(next));
    } catch {
      // Keep the session usable when browser storage is blocked.
    }
  }
  return (
    <Context.Provider value={{ ...preferences, update }}>
      {children}
    </Context.Provider>
  );
}
