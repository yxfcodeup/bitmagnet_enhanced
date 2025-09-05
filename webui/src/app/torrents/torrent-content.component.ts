import { Component, EventEmitter, inject, Input, Output } from "@angular/core";
import { catchError, EMPTY, tap } from "rxjs";
import { NgOptimizedImage } from "@angular/common";
import { TranslocoService } from "@jsverse/transloco";
import { FilesizePipe } from "../pipes/filesize.pipe";
import * as generated from "../graphql/generated";
import { GraphQLService } from "../graphql/graphql.service";
import { ErrorsService } from "../errors/errors.service";
import { BreakpointsService } from "../layout/breakpoints.service";
import { TimeAgoPipe } from "../pipes/time-ago.pipe";
import { AppModule } from "../app.module";
import { TorrentFilesTableComponent } from "./torrent-files-table.component";
import { TorrentEditTagsComponent } from "./torrent-edit-tags.component";
import {
  TorrentTab,
  torrentTabNames,
  TorrentTabSelection,
} from "./torrents-search.controller";
import { TorrentReprocessComponent } from "./torrent-reprocess.component";

/**
 * 种子内容组件
 * 显示单个种子的详细信息，包括元数据、文件列表、标签编辑等功能
 */
@Component({
  selector: "app-torrent-content",  // 组件选择器
  templateUrl: "./torrent-content.component.html",  // 模板文件路径
  styleUrl: "./torrent-content.component.scss",     // 样式文件路径
  standalone: true,               // 独立组件
  imports: [                      // 导入的子组件和管道
    AppModule,
    FilesizePipe,
    NgOptimizedImage,
    TimeAgoPipe,
    TorrentEditTagsComponent,
    TorrentFilesTableComponent,
    TorrentReprocessComponent,
  ],
})
export class TorrentContentComponent {
  breakpoints = inject(BreakpointsService);  // 响应式断点服务

  @Input() torrentContent: generated.TorrentContent;  // 输入的种子内容数据
  @Input() heading = true;      // 是否显示标题
  @Input() size = true;         // 是否显示大小信息
  @Input() peers = true;        // 是否显示peer信息
  @Input() published = true;    // 是否显示发布时间

  @Output() updated = new EventEmitter<null>();        // 更新事件发射器
  @Output() tabSelected = new EventEmitter<TorrentTabSelection>();  // 标签选择事件

  @Input() selectedTab: TorrentTabSelection = undefined;  // 当前选中的标签页

  transloco = inject(TranslocoService);  // 国际化服务
  grapql = inject(GraphQLService);       // GraphQL服务
  errors = inject(ErrorsService);        // 错误处理服务

  /**
   * 获取当前选中标签页的索引
   * @returns 标签页索引（从1开始）
   */
  get selectedTabIndex(): number {
    return torrentTabNames.indexOf(this.selectedTab as TorrentTab) + 1;
  }

  /**
   * 选择标签页
   * @param index - 标签页索引（从1开始）
   */
  selectTabIndex(index: number): void {
    this.selectedTab = torrentTabNames[index - 1];
    this.tabSelected.emit(this.selectedTab);
  }

  /**
   * 删除当前种子
   * 调用GraphQL API删除种子，处理成功和错误情况
   */
  delete() {
    this.grapql
      .torrentDelete({ infoHashes: [this.torrentContent.infoHash] })
      .pipe(
        catchError((err: Error) => {
          this.errors.addError(`Error deleting torrent: ${err.message}`);
          return EMPTY;
        }),
      )
      .pipe(
        tap(() => {
          this.updated.emit(null);
        }),
      )
      .subscribe();
  }

  /**
   * 获取指定键的属性值
   * @param key - 属性键名
   * @param source - 属性来源（可选）
   * @returns 属性值，如果不存在则返回undefined
   */
  getAttribute(key: string, source?: string): string | undefined {
    return this.torrentContent.content?.attributes?.find(
      (a) => a.key === key && (source === undefined || a.source === source),
    )?.value;
  }

  /**
   * 获取指定类型的集合名称列表
   * @param type - 集合类型
   * @returns 排序后的集合名称数组，如果没有则返回undefined
   */
  getCollections(type: string): string[] | undefined {
    const collections = this.torrentContent.content?.collections
      ?.filter((a) => a.type === type)
      .map((a) => a.name);
    return collections?.length ? collections.sort() : undefined;
  }

  /**
   * 获取文件数量
   * @returns 文件数量，如果是单文件则返回1，否则返回实际文件数量
   */
  filesCount(): number | undefined {
    if (this.torrentContent.torrent.filesStatus === "single") {
      return 1;
    }
    return this.torrentContent.torrent.filesCount ?? undefined;
  }
}
