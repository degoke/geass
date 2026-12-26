/** The line the server splits back into these words, quoting a word that holds a space or a quote. */
export function joinCommandLine(words = []) {
  return words
    .map((word) => (word !== "" && !/[\s'"\\]/.test(word) ? word : `'${word.replaceAll("'", "'\\''")}'`))
    .join(" ");
}

/** The routes of a service beside its main host and path, one host or host/path on each line. */
export function extraRoutes(ingress = {}) {
  const mainPath = ingress.path || "/";
  return (ingress.rules || [])
    .filter((rule) => !(rule.host === (ingress.host || "") && (rule.path || "/") === mainPath))
    .map((rule) => (rule.path && rule.path !== "/" ? `${rule.host}${rule.path}` : rule.host))
    .join("\n");
}
