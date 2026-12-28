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
import { catchError, EMPTY, map, Observable, Subscription, tap } from "rxjs";
import { takeUntilDestroyed } from "@angular/core/rxjs-interop";
import { COMMA, ENTER } from "@angular/cdk/keycodes";
import * as generated from "../graphql/generated";
import { BreakpointsService } from "../layout/breakpoints.service";
import { ErrorsService } from "../errors/errors.service";
import { GraphQLService } from "../graphql/graphql.service";
import { AppModule } from "../app.module";
import { TorrentReprocessComponent } from "./torrent-reprocess.component";
import { tagSuggestionStream } from "./tag-suggestions";

/**
 * 种子批量操作组件
 * 提供对多个选中种子进行批量操作的功能，包括标签管理、删除等
 */
@Component({
  selector: "app-torrents-bulk-actions", // 组件选择器
  standalone: true, // 独立组件
  imports: [AppModule, TorrentReprocessComponent], // 导入的模块和组件
  templateUrl: "./torrents-bulk-actions.component.html", // 模板文件路径
  styleUrl: "./torrents-bulk-actions.component.scss", // 样式文件路径
})
export class TorrentsBulkActionsComponent implements OnInit {
  private graphQLService = inject(GraphQLService); // GraphQL服务
  private errorsService = inject(ErrorsService); // 错误处理服务
  breakpoints = inject(BreakpointsService); // 响应式断点服务

  @Input() selectedItems$: Observable<generated.TorrentContent[]> =
    new Observable(); // 选中的种子项可观察对象
  @Output() updated = new EventEmitter<null>(); // 更新完成事件发射器

  readonly separatorKeysCodes = [ENTER, COMMA] as const; // 标签分隔键（回车和逗号）
  selectedTabIndex = 0; // 当前选中的标签页索引
  newTagCtrl = new FormControl<string>(""); // 新标签输入框控制器
  editedTags = Array<string>(); // 编辑中的标签列表
  suggestedTags = Array<string>(); // 建议的标签列表
  selectedItems = new Array<generated.TorrentContent>(); // 当前选中的种子项
  selectedInfoHashes = new Array<string>(); // 当前选中的种子信息哈希
  private suggestionsSub?: Subscription; // 标签建议流订阅（销毁时取消）
  private destroyRef = inject(DestroyRef); // 组件销毁引用

  /**
   * 组件初始化
   * 订阅选中项变化、初始化数据并接入防抖去重的标签建议流
   */
  ngOnInit() {
    this.selectedItems$
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((items) => {
        this.selectedItems = items; // 更新选中项
        this.selectedInfoHashes = items.map((i) => i.infoHash); // 提取信息哈希
      });
    this.newTagCtrl.reset(); // 重置输入框
    this.subscribeSuggestions(); // 接入标签建议流
  }

  /**
   * 选择标签页
   * @param index - 标签页索引
   */
  selectTab(index: number): void {
    this.selectedTabIndex = index;
  }

  /**
   * 获取选中种子的磁力链接
   * @returns 磁力链接字符串（每行一个）
   */
  getSelectedMagnetLinks(): string {
    return this.selectedItems.map((i) => i.torrent.magnetUri).join("\n");
  }

  /**
   * 获取选中种子的信息哈希
   * @returns 信息哈希字符串（每行一个）
   */
  getSelectedInfoHashesLines(): string {
    return this.selectedInfoHashes.join("\n");
  }

  /**
   * 添加标签
   * @param tagName - 要添加的标签名称
   */
  addTag(tagName: string) {
    if (!this.editedTags.includes(tagName)) {
      this.editedTags.push(tagName); // 避免重复添加
    }
    this.newTagCtrl.reset(); // 重置输入框
    this.refreshSuggestions(); // 排除项变化，立即刷新建议
  }

  /**
   * 删除标签
   * @param tagName - 要删除的标签名称
   */
  deleteTag(tagName: string) {
    this.editedTags = this.editedTags.filter((t) => t !== tagName); // 过滤掉要删除的标签
    this.refreshSuggestions(); // 排除项变化，立即刷新建议
  }

  /**
   * 重命名标签
   * @param fromTagName - 原标签名称
   * @param toTagName - 新标签名称
   */
  renameTag(fromTagName: string, toTagName: string) {
    this.editedTags = this.editedTags.map(
      (t) => (t === fromTagName ? toTagName : t), // 替换标签名称
    );
    this.refreshSuggestions(); // 排除项变化，立即刷新建议
  }

  /**
   * 添加标签（PUT操作）
   * 将编辑的标签添加到选中的种子
   */
  putTags() {
    const infoHashes = this.selectedItems.map(({ infoHash }) => infoHash);
    if (!infoHashes.length) {
      return; // 没有选中种子则返回
    }
    if (this.newTagCtrl.value) {
      this.addTag(this.newTagCtrl.value); // 如果有输入值则先添加
    }
    return this.graphQLService
      .torrentPutTags({
        infoHashes,
        tagNames: this.editedTags, // 要添加的标签
      })
      .pipe(
        catchError((err: Error) => {
          this.errorsService.addError(`Error putting tags: ${err.message}`); // 错误处理
          return EMPTY;
        }),
      )
      .pipe(
        tap(() => {
          this.updated.emit(); // 发射更新完成事件
        }),
      )
      .subscribe();
  }

  /**
   * 设置标签（SET操作）
   * 用编辑的标签替换选中种子的所有标签
   */
  setTags() {
    const infoHashes = this.selectedItems.map(({ infoHash }) => infoHash);
    if (!infoHashes.length) {
      return; // 没有选中种子则返回
    }
    if (this.newTagCtrl.value) {
      this.addTag(this.newTagCtrl.value); // 如果有输入值则先添加
    }
    return this.graphQLService
      .torrentSetTags({
        infoHashes,
        tagNames: this.editedTags, // 要设置的标签
      })
      .pipe(
        catchError((err: Error) => {
          this.errorsService.addError(`Error setting tags: ${err.message}`); // 错误处理
          return EMPTY;
        }),
      )
      .pipe(
        tap(() => {
          this.updated.emit(); // 发射更新完成事件
        }),
      )
      .subscribe();
  }

  /**
   * 删除标签
   * 从选中种子中删除指定的标签
   */
  deleteTags() {
    const infoHashes = this.selectedItems.map(({ infoHash }) => infoHash);
    if (!infoHashes.length) {
      return; // 没有选中种子则返回
    }
    if (this.newTagCtrl.value) {
      this.addTag(this.newTagCtrl.value); // 如果有输入值则先添加
    }
    return this.graphQLService
      .torrentDeleteTags({
        infoHashes,
        tagNames: this.editedTags, // 要删除的标签
      })
      .pipe(
        catchError((err: Error) => {
          this.errorsService.addError(`Error deleting tags: ${err.message}`); // 错误处理
          return EMPTY;
        }),
      )
      .pipe(
        tap(() => {
          this.updated.emit(); // 发射更新完成事件
        }),
      )
      .subscribe();
  }

  /**
   * 接入标签建议流：输入防抖去重后加载，订阅随组件销毁取消
   */
  private subscribeSuggestions() {
    this.suggestionsSub = tagSuggestionStream(
      this.newTagCtrl,
      this.destroyRef,
      (prefix, exclusions) =>
        this.graphQLService
          .torrentSuggestTags({
            input: {
              prefix, // 当前输入的前缀
              exclusions, // 排除已编辑的标签
            },
          })
          .pipe(map((result) => result.suggestions.map((t) => t.name))),
      () => this.editedTags,
    ).subscribe((tags) => {
      // 更新建议标签列表
      this.suggestedTags.splice(0, this.suggestedTags.length, ...tags);
    });
  }

  /**
   * 排除项变化（add/delete/rename）后重新订阅同一流，立即刷新最新结果
   */
  private refreshSuggestions() {
    this.suggestionsSub?.unsubscribe();
    this.subscribeSuggestions();
  }

  /**
   * 删除选中种子
   * 批量删除选中的种子
   */
  deleteTorrents() {
    const infoHashes = this.selectedItems.map(({ infoHash }) => infoHash);
    this.graphQLService
      .torrentDelete({ infoHashes }) // 删除种子
      .pipe(
        catchError((err: Error) => {
          this.errorsService.addError(
            `Error deleting torrents: ${err.message}`, // 错误处理
          );
          return EMPTY;
        }),
      )
      .pipe(
        tap(() => {
          this.updated.emit(); // 发射更新完成事件
        }),
      )
      .subscribe();
  }
}
