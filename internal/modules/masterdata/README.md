# masterdata 模块

主数据模块：客商、物料、BOM、仓库、科目、币种、税率、计量单位、价格体系。

当前为目录骨架，待接入领域模型、数据库仓储和 API。

Stage 4D-2：物料增加 `batch_managed`、`serial_managed`、`shelf_life_days` 跟踪属性（创建后标记不可变；`shelf_life_days > 0` 需批次管理），列表/详情返回；批次/序列号/保质期规则见 inventory 模块“批次 / 序列号 / 保质期与追溯”章节。
