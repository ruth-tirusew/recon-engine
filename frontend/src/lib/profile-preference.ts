const DEFAULT_PROFILE_KEY = 'recon_default_profile_id';

export function getDefaultProfileId(): string {
  if (typeof localStorage === 'undefined') return '';
  return localStorage.getItem(DEFAULT_PROFILE_KEY) ?? '';
}

export function setDefaultProfileId(id: string) {
  if (typeof localStorage === 'undefined') return;
  if (id) {
    localStorage.setItem(DEFAULT_PROFILE_KEY, id);
  } else {
    localStorage.removeItem(DEFAULT_PROFILE_KEY);
  }
}
