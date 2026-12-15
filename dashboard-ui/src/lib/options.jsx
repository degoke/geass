import { createContext, useContext, useMemo } from "react";

const standalone = Object.freeze({
  embedded: false,
  logos: undefined,
  onUnauthorized: undefined,
});

const OptionsContext = createContext(standalone);

export function DashboardOptionsProvider({ logos, onUnauthorized, children }) {
  const value = useMemo(() => ({ embedded: true, logos, onUnauthorized }), [logos, onUnauthorized]);
  return <OptionsContext.Provider value={value}>{children}</OptionsContext.Provider>;
}

export function useDashboardOptions() {
  return useContext(OptionsContext);
}
