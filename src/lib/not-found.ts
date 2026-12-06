export const BILIBILI_REDIRECT = "https://www.bilibili.com/video/BV1GJ411x7h7/";
export const YOUTUBE_REDIRECT = "https://www.youtube.com/watch?v=dQw4w9WgXcQ";

/** Locale is an explicit approximation, not a claim about the user's country. */
export function unknownHostRedirect(languages: readonly string[]): string {
  return languages.some((language) => language.toLowerCase().split("-")[0] === "zh")
    ? BILIBILI_REDIRECT
    : YOUTUBE_REDIRECT;
}
