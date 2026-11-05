export function lineReader(onLine: (line: string) => void) {
  let pending = "";
  return {
    push: (chunk: string) => {
      let start = 0;
      for (
        let newline = chunk.indexOf("\n");
        newline !== -1;
        newline = chunk.indexOf("\n", start)
      ) {
        onLine(pending + chunk.slice(start, newline));
        pending = "";
        start = newline + 1;
      }
      pending += chunk.slice(start);
    },
    end: () => {
      if (pending) onLine(pending);
      pending = "";
    },
  };
}

export function peekString(line: string, prefix: string): string | undefined {
  if (!line.startsWith(prefix)) return undefined;
  const end = line.indexOf('"', prefix.length);
  return end === -1 ? undefined : line.slice(prefix.length, end);
}
