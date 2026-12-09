// Client-only pastel themes (VerdeVault design system). The choice lives in localStorage.
export interface Theme {
  id: string;
  label: string;
  hint: string;
  swatch: string; // main color, only used for the preview chip
  soft: string; // soft container color, only used for the preview chip
  light: string; // surface tint, the first of the three preview dots
}

export const themes: Theme[] = [
  { id: "verde", label: "Verde Pastello", hint: "Predefinito · Salvia, menta e foresta", swatch: "#186c41", soft: "#caebd0", light: "#f1f5ee" },
  { id: "lavanda", label: "Lavanda Pastello", hint: "Lilla tenue e viola polvere", swatch: "#5e4b8b", soft: "#e7dff8", light: "#f3f0f9" },
  { id: "pesca", label: "Pesca Pastello", hint: "Caldo albicocca e terracotta chiara", swatch: "#9c4e34", soft: "#fce2d8", light: "#faf1ec" },
  { id: "azzurro", label: "Azzurro Pastello", hint: "Cielo chiaro e carta da zucchero", swatch: "#246385", soft: "#d6ecf8", light: "#ecf3f8" },
  { id: "rosa", label: "Rosa Cipria Pastello", hint: "Quarzo rosato e petalo morbido", swatch: "#8f3d5e", soft: "#f9dce7", light: "#f9eef3" },
  { id: "crema", label: "Giallo Crema Pastello", hint: "Miele chiaro, burro e vaniglia", swatch: "#785b1a", soft: "#f7eac6", light: "#f8f3e6" },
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
