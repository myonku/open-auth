export function pageMeta(name: string) {
  return document.querySelector<HTMLMetaElement>('meta[name="' + name + '"]')?.content ?? '';
}
