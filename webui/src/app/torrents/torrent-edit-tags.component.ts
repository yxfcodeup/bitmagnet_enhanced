import {
  Component,
  DestroyRef,
  EventEmitter,
  inject,
  Input,
  OnInit,
  Output,
} from "@angular/core";
import { FormControl } from "@angular/forms";
import { TranslocoService } from "@jsverse/transloco";
import { catchError, EMPTY, map, tap } from "rxjs";
import { COMMA, ENTER } from "@angular/cdk/keycodes";
import * as generated from "../graphql/generated";
import { AppModule } from "../app.module";
import { GraphQLService } from "../graphql/graphql.service";
import { ErrorsService } from "../errors/errors.service";
import normalizeTagInput from "../util/normalizeTagInput";
import { tagSuggestionStream } from "./tag-suggestions";

/**
 * 种子标签编辑组件
 * 提供添加、重命名、删除种子标签的功能，支持标签建议
 */
@Component({
  selector: "app-torrent-edit-tags", // 组件选择器
  standalone: true, // 独立组件
  imports: [AppModule], // 导入的模块
  templateUrl: "./torrent-edit-tags.component.html", // 模板文件路径
  styleUrl: "./torrent-edit-tags.component.scss", // 样式文件路径
})
export class TorrentEditTagsComponent implements OnInit {
  @Input() torrentContent: generated.TorrentContent; // 输入的种子内容数据

  newTagCtrl = new FormControl<string>(""); // 新标签输入框控制器
  protected editedTags = Array<string>(); // 编辑中的标签列表
  public readonly suggestedTags = Array<string>(); // 建议的标签列表

  transloco = inject(TranslocoService); // 国际化服务
  grapql = inject(GraphQLService); // GraphQL服务
  errors = inject(ErrorsService); // 错误处理服务
  private destroyRef = inject(DestroyRef); // 组件销毁引用

  readonly separatorKeysCodes = [ENTER, COMMA] as const; // 标签分隔键（回车和逗号）

  @Output() updated = new EventEmitter<null>(); // 更新完成事件发射器

  /**
   * 组件初始化
   * 设置标签输入框的规范化监听与防抖去重的标签建议流
   */
  ngOnInit() {
    this.newTagCtrl.valueChanges.subscribe((value) => {
      if (value) {
        value = normalizeTagInput(value); // 规范化标签输入
        this.newTagCtrl.setValue(value, { emitEvent: false }); // 不回环触发建议流
      }
    });
    tagSuggestionStream(
      this.newTagCtrl,
      this.destroyRef,
      (prefix, exclusions) =>
        this.grapql
          .torrentSuggestTags({
            input: {
              prefix, // 当前输入的前缀
              exclusions, // 排除已存在的标签
            },
          })
          .pipe(map((result) => result.suggestions.map((t) => t.name))),
      () => this.torrentContent.torrent.tagNames,
    ).subscribe((tags) => {
      // 更新建议标签列表
      this.suggestedTags.splice(0, this.suggestedTags.length, ...tags);
    });
    this.editedTags = this.torrentContent.torrent.tagNames; // 初始化编辑标签列表
    this.newTagCtrl.reset(); // 重置输入框
  }

  /**
   * 添加新标签
   * @param tagName - 要添加的标签名称
   */
  addTag(tagName: string) {
    this.editTags((tags) => [...tags, tagName]); // 将新标签添加到列表
    this.saveTags(); // 保存标签
  }

  /**
   * 重命名标签
   * @param oldTagName - 原标签名称
   * @param newTagName - 新标签名称
   */
  renameTag(oldTagName: string, newTagName: string) {
    this.editTags(
      (tags) => tags.map((t) => (t === oldTagName ? newTagName : t)), // 替换标签名称
    );
    this.saveTags(); // 保存标签
  }

  /**
   * 删除标签
   * @param tagName - 要删除的标签名称
   */
  deleteTag(tagName: string) {
    this.editTags((tags) => tags.filter((t) => t !== tagName)); // 过滤掉要删除的标签
    this.saveTags(); // 保存标签
  }

  /**
   * 编辑标签列表的内部方法
   * @param fn - 处理标签列表的函数
   */
  private editTags(fn: (tagNames: string[]) => string[]) {
    this.editedTags = fn(this.editedTags); // 应用标签编辑函数
    this.newTagCtrl.reset(); // 重置输入框
  }

  /**
   * 保存标签到服务器
   * 调用GraphQL API更新种子的标签
   */
  saveTags(): void {
    this.grapql
      .torrentSetTags({
        infoHashes: [this.torrentContent.infoHash], // 种子哈希
        tagNames: this.editedTags, // 编辑后的标签列表
      })
      .pipe(
        catchError((err: Error) => {
          this.errors.addError(`Error saving tags: ${err.message}`); // 错误处理
          return EMPTY;
        }),
      )
      .pipe(
        tap(() => {
          this.updated.emit(null); // 发射更新完成事件
        }),
      )
      .subscribe();
  }
}
