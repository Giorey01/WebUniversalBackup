// Client-only pastel themes (VerdeVault design system). The choice lives in localStorage.
export interface Theme {
  id: string;
  label: string;
  hint: string;
  swatch: string; // main color, only used for the preview chip
  soft: string; // soft container color, only used for the preview chip
}

export const themes: Theme[] = [
  { id: "verde", label: "Verde pastello", hint: "Menta e salvia, il tema predefinito", swatch: "#186c41", soft: "#caebd0" },
  { id: "lavanda", label: "Lavanda pastello", hint: "Viola tenue e glicine", swatch: "#5e4b8b", soft: "#e7dff8" },
  { id: "pesca", label: "Pesca pastello", hint: "Albicocca e terracotta chiara", swatch: "#9c4e34", soft: "#fce2d8" },
  { id: "azzurro", label: "Azzurro pastello", hint: "Cielo chiaro e carta da zucchero", swatch: "#246385", soft: "#d6ecf8" },
  { id: "rosa", label: "Rosa cipria pastello", hint: "Quarzo rosato e petalo morbido", swatch: "#8f3d5e", soft: "#f9dce7" },
  { id: "crema", label: "Giallo crema pastello", hint: "Burro e sabbia dorata", swatch: "#785b1a", soft: "#f7eac6" },
];

const KEY = "wub.theme";

export function savedTheme(): string {
  const id = localStorage.getItem(KEY);
  return themes.some((t) => t.id === id) ? id! : "verde";
}

export function applyTheme(id: string) {
  document.documentElement.dataset.theme = id;
}

export function saveTheme(id: string) {
  localStorage.setItem(KEY, id);
  applyTheme(id);
}
