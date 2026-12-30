<template>
  <div>
    <PageHeader
      title="数据范围"
      description="按角色、用户、组织配置 all/company/dept/self 数据范围；变更下一请求生效并写入审计日志。"
    >
      <el-button v-if="canWrite" type="primary" @click="openCreate">新建数据范围规则</el-button>
    </PageHeader>

    <el-card shadow="never" class="section-card">
      <template #header>
        <div class="card-header">
          <span>数据范围规则（{{ rules.length }}）</span>
          <small class="muted">优先级：超级管理员 &gt; 用户规则 &gt; 角色规则（取最宽）&gt; 组织规则 &gt; 成员关系回退 &gt; 默认 self</small>
        </div>
      </template>
      <el-table v-loading="loading" :data="rules" border stripe>
        <el-table-column label="主体" min-width="220">
          <template #default="{ row }">
            <el-tag size="small" effect="plain">{{ subjectLabel(row.subject_type) }}</el-tag>
            <span class="subject-name">{{ row.subject_name || row.subject_code || row.subject_id }}</span>
            <small v-if="row.subject_code && row.subject_name" class="muted">（{{ row.subject_code }}）</small>
          </template>
        </el-table-column>
        <el-table-column label="数据范围" width="140">
          <template #default="{ row }">
            <el-tag :type="scopeTag(row.data_scope)" size="small">{{ scopeLabel(row.data_scope) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="updated_at" label="更新时间" min-width="170">
          <template #default="{ row }">{{ formatDate(row.updated_at) }}</template>
        </el-table-column>
        <el-table-column v-if="canWrite" label="操作" width="150" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openEdit(row)">编辑</el-button>
            <el-button link type="danger" @click="removeRule(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-card shadow="never" class="section-card">
      <template #header>
        <div class="card-header">
          <span>用户生效范围预览</span>
          <small class="muted">选择用户查看当前生效范围、来源与可访问组织</small>
        </div>
      </template>
      <div class="effective-toolbar">
        <el-select
          v-model="selectedUserId"
          filterable
          clearable
          placeholder="选择用户"
          style="width: 320px"
          @change="loadEffective"
        >
          <el-option
            v-for="user in users"
            :key="user.id"
            :label="`${user.display_name}（${user.username}）`"
            :value="user.id"
          />
        </el-select>
        <el-button :loading="effectiveLoading" :disabled="!selectedUserId" @click="loadEffective(selectedUserId)">
          查询生效范围
        </el-button>
      </div>

      <el-descriptions v-if="effective" :column="2" border class="effective-detail">
        <el-descriptions-item label="用户">
          {{ effective.display_name }}（{{ effective.username }}）
        </el-descriptions-item>
        <el-descriptions-item label="超级管理员">
          {{ effective.is_super_admin ? '是' : '否' }}
        </el-descriptions-item>
        <el-descriptions-item label="角色">
          {{ effective.roles.length ? effective.roles.join('、') : '无' }}
        </el-descriptions-item>
        <el-descriptions-item label="主组织">
          {{ effective.primary_org ? `${effective.primary_org.name}（${effective.primary_org.code}）` : '未设置' }}
        </el-descriptions-item>
        <el-descriptions-item label="生效范围">
          <el-tag :type="scopeTag(effective.effective_scope)" size="small">
            {{ scopeLabel(effective.effective_scope) }}（{{ effective.effective_scope }}）
          </el-tag>
        </el-descriptions-item>
        <el-descriptions-item label="生效来源">
          {{ sourceLabel(effective.effective_source) }}（{{ effective.effective_source }}）
        </el-descriptions-item>
        <el-descriptions-item label="可访问组织" :span="2">
          <div v-if="effective.accessible_organizations.length" class="org-list">
            <el-tag v-for="org in effective.accessible_organizations" :key="org.id" size="small" effect="plain">
              {{ org.name }}（{{ org.code }}）
            </el-tag>
          </div>
          <span v-else class="muted">无可访问组织</span>
        </el-descriptions-item>
      </el-descriptions>
      <el-empty v-else description="选择用户后查看生效数据范围" :image-size="72" />
    </el-card>

    <el-dialog v-model="dialogVisible" :title="editing ? '编辑数据范围规则' : '新建数据范围规则'" width="680px">
      <el-form :model="form" label-width="100px">
        <el-form-item label="主体类型" required>
          <el-select v-model="form.subjectType" :disabled="editing" style="width: 100%" @change="onSubjectTypeChange">
            <el-option label="角色" value="role" />
            <el-option label="用户" value="user" />
            <el-option label="组织" value="org" />
          </el-select>
        </el-form-item>
        <el-form-item label="主体" required>
          <el-select
            v-model="form.subjectId"
            :disabled="editing"
            filterable
            placeholder="选择角色/用户/组织"
            style="width: 100%"
          >
            <el-option v-for="option in subjectOptions" :key="option.id" :label="option.label" :value="option.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="数据范围" required>
          <el-select v-model="form.dataScope" style="width: 100%">
            <el-option label="全部（all）" value="all" />
            <el-option label="公司（company）" value="company" />
            <el-option label="部门（dept）" value="dept" />
            <el-option label="仅本人（self）" value="self" />
          </el-select>
        </el-form-item>
        <el-form-item>
          <el-button :loading="previewLoading" @click="runPreview">预览影响</el-button>
          <span class="form-hint">按“假设该规则已保存、其他规则不变”计算受影响用户</span>
        </el-form-item>
      </el-form>

      <div v-if="preview" class="preview-block">
        <p class="preview-title">
          受影响用户（{{ preview.total }}）· 规则范围：{{ scopeLabel(preview.data_scope) }}（{{ preview.data_scope }}）
        </p>
        <el-table :data="preview.affected_users" border stripe max-height="260" size="small">
          <el-table-column label="用户" min-width="150">
            <template #default="{ row }">{{ row.display_name }}（{{ row.username }}）</template>
          </el-table-column>
          <el-table-column label="当前范围" width="150">
            <template #default="{ row }">
              {{ scopeLabel(row.current_scope) }}（{{ row.current_source }}）
            </template>
          </el-table-column>
          <el-table-column label="预览范围" width="150">
            <template #default="{ row }">
              {{ scopeLabel(row.preview_scope) }}（{{ row.preview_source }}）
            </template>
          </el-table-column>
        </el-table>
      </div>

      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="submit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import {
  systemApi,
  type DataScope,
  type DataScopePreview,
  type DataScopeRule,
  type DataScopeUserEffective,
  type PermissionSubjectType,
  type SubjectOrgOption,
  type SubjectRoleOption,
  type SubjectUserOption
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'

const authStore = useAuthStore()
const canWrite = computed(() => authStore.hasPermission('system.data_scope.write'))

const rules = ref<DataScopeRule[]>([])
const roles = ref<SubjectRoleOption[]>([])
const users = ref<SubjectUserOption[]>([])
const organizations = ref<SubjectOrgOption[]>([])
const loading = ref(false)
const saving = ref(false)
const previewLoading = ref(false)
const effectiveLoading = ref(false)
const dialogVisible = ref(false)
const editing = ref(false)
const selectedUserId = ref('')
const effective = ref<DataScopeUserEffective | null>(null)
const preview = ref<DataScopePreview | null>(null)

const form = reactive({
  subjectType: 'role' as PermissionSubjectType,
  subjectId: '',
  dataScope: 'self' as DataScope
})

let previewSequence = 0
let effectiveSequence = 0

watch(
  () => [form.subjectType, form.subjectId, form.dataScope],
  () => {
    previewSequence += 1
    preview.value = null
    previewLoading.value = false
  }
)

const subjectOptions = computed(() => {
  if (form.subjectType === 'role') {
    return roles.value.map((role) => ({ id: role.id, label: `${role.name}（${role.code}）` }))
  }
  if (form.subjectType === 'user') {
    return users.value.map((user) => ({
      id: user.id,
      label: `${user.display_name}（${user.username}）`
    }))
  }
  return organizations.value.map((org) => ({ id: org.id, label: `${org.name}（${org.code}）` }))
})

function subjectLabel(type: string): string {
  const labels: Record<string, string> = { role: '角色', user: '用户', org: '组织' }
  return labels[type] ?? type
}

function scopeLabel(scope: string): string {
  const labels: Record<string, string> = {
    all: '全部',
    company: '公司',
    dept: '部门',
    self: '仅本人'
  }
  return labels[scope] ?? scope
}

function scopeTag(scope: string): 'success' | 'warning' | 'info' | 'primary' | 'danger' {
  if (scope === 'all') return 'danger'
  if (scope === 'company') return 'warning'
  if (scope === 'dept') return 'primary'
  return 'info'
}

function sourceLabel(source: string): string {
  const labels: Record<string, string> = {
    super_admin: '超级管理员',
    user: '用户规则',
    role: '角色规则',
    org: '组织规则',
    membership: '成员关系回退',
    default: '默认值'
  }
  return labels[source] ?? source
}

function formatDate(value: string): string {
  if (!value) return '-'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

async function loadRules() {
  loading.value = true
  try {
    rules.value = await systemApi.dataScope.rules()
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '加载数据范围规则失败')
  } finally {
    loading.value = false
  }
}

async function loadOptions() {
  try {
    const subjects = await systemApi.permissionSubjects()
    roles.value = subjects.roles
    users.value = subjects.users
    organizations.value = subjects.organizations
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '加载主体选项失败')
  }
}

async function loadAll() {
  await Promise.all([loadRules(), loadOptions()])
}

function onSubjectTypeChange() {
  form.subjectId = ''
}

function openCreate() {
  editing.value = false
  form.subjectType = 'role'
  form.subjectId = ''
  form.dataScope = 'self'
  preview.value = null
  dialogVisible.value = true
}

function openEdit(rule: DataScopeRule) {
  editing.value = true
  form.subjectType = rule.subject_type
  form.subjectId = rule.subject_id
  form.dataScope = rule.data_scope
  preview.value = null
  dialogVisible.value = true
}

async function runPreview() {
  if (!form.subjectId) {
    ElMessage.warning('请选择主体')
    return
  }
  const request = ++previewSequence
  previewLoading.value = true
  try {
    const result = await systemApi.dataScope.preview({
      subject_type: form.subjectType,
      subject_id: form.subjectId,
      data_scope: form.dataScope
    })
    if (request !== previewSequence) return
    preview.value = result
  } catch (error) {
    if (request !== previewSequence) return
    ElMessage.error(error instanceof Error ? error.message : '预览影响失败')
  } finally {
    if (request === previewSequence) {
      previewLoading.value = false
    }
  }
}

async function submit() {
  if (!form.subjectId) {
    ElMessage.warning('请选择主体')
    return
  }
  saving.value = true
  try {
    await systemApi.dataScope.upsertRule({
      subject_type: form.subjectType,
      subject_id: form.subjectId,
      data_scope: form.dataScope
    })
    ElMessage.success('数据范围规则已保存，下一次请求生效')
    dialogVisible.value = false
    await loadRules()
    if (selectedUserId.value) {
      await loadEffective(selectedUserId.value)
    }
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '保存数据范围规则失败')
  } finally {
    saving.value = false
  }
}

async function removeRule(rule: DataScopeRule) {
  try {
    await ElMessageBox.confirm(
      `确认删除 ${subjectLabel(rule.subject_type)} ${rule.subject_name || rule.subject_code} 的数据范围规则？删除后将按优先级回退。`,
      '删除数据范围规则',
      { type: 'warning' }
    )
  } catch {
    return
  }
  try {
    await systemApi.dataScope.removeRule(rule.subject_type, rule.subject_id)
    ElMessage.success('数据范围规则已删除')
    await loadRules()
    if (selectedUserId.value) {
      await loadEffective(selectedUserId.value)
    }
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '删除数据范围规则失败')
  }
}

async function loadEffective(userId: string | undefined) {
  const request = ++effectiveSequence
  if (!userId) {
    effective.value = null
    effectiveLoading.value = false
    return
  }
  const requestedUserID = userId
  if (effective.value && effective.value.user_id !== requestedUserID) {
    effective.value = null
  }
  effectiveLoading.value = true
  try {
    const result = await systemApi.dataScope.userEffective(userId)
    if (request !== effectiveSequence || selectedUserId.value !== requestedUserID) return
    effective.value = result
  } catch (error) {
    if (request !== effectiveSequence || selectedUserId.value !== requestedUserID) return
    effective.value = null
    ElMessage.error(error instanceof Error ? error.message : '查询生效范围失败')
  } finally {
    if (request === effectiveSequence) {
      effectiveLoading.value = false
    }
  }
}

onMounted(loadAll)
</script>

<style scoped>
.section-card {
  margin-bottom: 16px;
}

.card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.muted {
  color: #64748b;
  font-size: 12px;
}

.subject-name {
  margin-left: 8px;
}

.effective-toolbar {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 16px;
}

.effective-detail {
  margin-top: 8px;
}

.org-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.preview-block {
  margin-top: 8px;
}

.preview-title {
  margin: 0 0 8px;
  color: #334155;
  font-size: 13px;
}

.form-hint {
  margin-left: 12px;
  color: #64748b;
  font-size: 12px;
}
</style>
