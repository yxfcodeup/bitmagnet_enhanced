import * as generated from "../graphql/generated";

/**
 * 内容类型信息接口
 * 定义每种内容类型的单数名称、复数名称和图标
 */
type ContentTypeInfo = {
  singular: string;    // 单数形式名称
  plural: string;      // 复数形式名称
  icon: string;        // 图标名称
};

/**
 * 内容类型映射表
 * 将内容类型枚举映射到对应的显示信息
 */
export const contentTypeMap: Record<
  generated.ContentType | "null",  // 支持的内容类型，包括"null"表示未知类型
  ContentTypeInfo
> = {
  movie: {
    singular: "Movie",
    plural: "Movies",
    icon: "movie",
  },
  tv_show: {
    singular: "TV Show",
    plural: "TV Shows",
    icon: "live_tv",
  },
  music: {
    singular: "Music",
    plural: "Music",
    icon: "music_note",
  },
  ebook: {
    singular: "E-Book",
    plural: "E-Books",
    icon: "auto_stories",
  },
  comic: {
    singular: "Comic",
    plural: "Comics",
    icon: "comic_bubble",
  },
  audiobook: {
    singular: "Audiobook",
    plural: "Audiobooks",
    icon: "mic",
  },
  software: {
    singular: "Software",
    plural: "Software",
    icon: "desktop_windows",
  },
  game: {
    singular: "Game",
    plural: "Games",
    icon: "sports_esports",
  },
  xxx: {
    singular: "XXX",
    plural: "XXX",
    icon: "18_up_rating",
  },
  null: {
    singular: "Unknown",
    plural: "Unknown",
    icon: "question_mark",
  },
};

/**
 * 内容类型列表
 * 将映射表转换为便于使用的数组形式
 */
export const contentTypeList = Object.entries(contentTypeMap).map(
  ([key, info]) => ({
    key: key as keyof typeof contentTypeMap,  // 类型键名
    ...info,                                  // 展开内容类型信息
  }),
);

/**
 * 根据键名获取内容类型信息
 * @param key - 内容类型键名
 * @returns 对应的内容类型信息，如果键名无效则返回undefined
 */
export const contentTypeInfo = (
  key?: string | null,
): ContentTypeInfo | undefined =>
  key ? contentTypeMap[key as generated.ContentType] : undefined;
