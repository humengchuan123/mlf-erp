<template>
  <div>
    <PageHeader
      title="字段策略"
      description="受保护字段默认隐藏；按角色、用户或组织配置允许、脱敏、隐藏与写权限。"
    >
      <el-button v-if="canWrite" type="primary" @click="openCreate">新建字段策略</el-button>
    </PageHeader>

    <el-card shadow="never" class="section-card">
      <template #header>
        <div class="card-header">
          <span>字段策略（{{ policies.length }}）</span>
          <small class="muted">优先级：用户策略 &gt; 角色策略（多角色取最宽）&gt; 组织策略 &gt; 默认隐藏</small>
        </div>
      </template>
      <el-table v-loading="loading" :data="policies" border stripe>
        <el-table-column label="主体" min-width="190">
          <template #default="{ row }">
            <el-tag size="small" effect="plain">{{ subjectLabel(row.subject_type) }}</el-tag>
            <span class="subject-name">{{ row.subject_name || row.subject_code || row.subject_id }}</span>
            <small v-if="row.subject_code && row.subject_name" class="muted">（{{ row.subject_code }}）</small>
          </template>
        </el-table-column>
        <el-table-column label="字段" min-width="210">
          <template #default="{ row }">
            <div class="field-cell">
              <span>{{ row.resource }}.{{ row.field }}</span>
              <small class="muted">{{ catalogLabel(row.resource, row.field) }}</small>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="读取策略" width="110">
          <template #default="{ row }">
            <el-tag :type="readModeTag(row.read_mode)" size="small">{{ readModeLabel(row.read_mode) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="写入" width="100">
          <template #default="{ row }">
            <el-tag :type="row.write_allowed ? 'success' : 'info'" size="small">
              {{ row.write_allowed ? '允许' : '禁止' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="updated_at" label="更新时间" min-width="170">
          <template #default="{ row }">{{ formatDate(row.updated_at) }}</template>
        </el-table-column>
        <el-table-column v-if="canWrite" label="操作" width="150" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openEdit(row)">编辑</el-button>
            <el-button link type="danger" @click="removePolicy(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-card shadow="never" class="section-card">
      <template #header>
        <div class="card-header">
          <span>受保护字段目录（{{ catalog.length }}）</span>
          <small class="muted">未授权时 API 响应不返回字段；脱敏返回 ***；写操作在服务端校验</small>
        </div>
      </template>
      <el-table :data="catalog" border stripe max-height="420">
        <el-table-column prop="resource" label="资源" min-width="200" />
        <el-table-column prop="field" label="字段" min-width="150" />
        <el-table-column prop="module" label="模块" width="110" />
        <el-table-column prop="label" label="名称" min-width="140" />
        <el-table-column label="默认读取" width="110">
          <template #default>
            <el-tag type="danger" size="small">隐藏</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="默认写入" width="110">
          <template #default>
            <el-tag type="info" size="small">禁止</el-tag>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-dialog v-model="dialogVisible" :title="editingID ? '编辑字段策略' : '新建字段策略'" width="620px">
      <el-form :model="form" label-width="100px">
        <el-form-item label="主体类型" required>
          <el-select v-model="form.subjectType" :disabled="Boolean(editingID)" style="width: 100%" @change="onSubjectTypeChange">
            <el-option label="角色" value="role" />
            <el-option label="用户" value="user" />
            <el-option label="组织" value="org" />
          </el-select>
        </el-form-item>
        <el-form-item label="主体" required>
          <el-select
            v-model="form.subjectId"
            :disabled="Boolean(editingID)"
            filterable
            placeholder="选择角色/用户/组织"
            style="width: 100%"
          >
            <el-option v-for="option in subjectOptions" :key="option.id" :label="option.label" :value="option.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="资源" required>
          <el-select v-model="form.resource" :disabled="Boolean(editingID)" style="width: 100%" @change="onResourceChange">
            <el-option v-for="resource in resourceOptions" :key="resource" :label="resource" :value="resource" />
          </el-select>
        </el-form-item>
        <el-form-item label="字段" required>
          <el-select v-model="form.field" :disabled="Boolean(editingID)" style="width: 100%">
            <el-option
              v-for="item in fieldOptions"
              :key="item.field"
              :label="`${item.field}（${item.label}）`"
              :value="item.field"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="读取策略" required>
          <el-select v-model="form.readMode" style="width: 100%">
            <el-option label="允许（返回原值）" value="allow" />
            <el-option label="脱敏（返回 ***）" value="mask" />
            <el-option label="隐藏（移除字段）" value="deny" />
          </el-select>
        </el-form-item>
        <el-form-item label="允许写入">
          <el-switch v-model="form.writeAllowed" />
          <span class="form-hint">关闭后该主体无法通过受保护写接口修改对应字段</span>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="submit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import {
  systemApi,
  type FieldCatalogItem,
  type FieldPolicy,
  type FieldPolicyReadMode,
  type Organization,
  type PermissionSubjectType,
  type SystemRole,
  type SystemUser
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'

const authStore = useAuthStore()
const canWrite = computed(() => authStore.hasPermission('system.field_policy.write'))

const catalog = ref<FieldCatalogItem[]>([])
const policies = ref<FieldPolicy[]>([])
const roles = ref<SystemRole[]>([])
const users = ref<SystemUser[]>([])
const organizations = ref<Organization[]>([])
const loading = ref(false)
const saving = ref(false)
const dialogVisible = ref(false)
const editingID = ref('')

const form = reactive({
  subjectType: 'role' as PermissionSubjectType,
  subjectId: '',
  resource: '',
  field: '',
  readMode: 'allow' as FieldPolicyReadMode,
  writeAllowed: false
})

const resourceOptions = computed(() => Array.from(new Set(catalog.value.map((item) => item.resource))))
const fieldOptions = computed(() => catalog.value.filter((item) => item.resource === form.resource))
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

function flattenOrganizations(items: Organization[], result: Organization[] = []): Organization[] {
  for (const item of items) {
    result.push(item)
    if (item.children?.length) {
      flattenOrganizations(item.children, result)
    }
  }
  return result
}

function subjectLabel(type: string): string {
  const labels: Record<string, string> = { role: '角色', user: '用户', org: '组织' }
  return labels[type] ?? type
}

function readModeLabel(mode: string): string {
  const labels: Record<string, string> = { allow: '允许', mask: '脱敏', deny: '隐藏' }
  return labels[mode] ?? mode
}

function readModeTag(mode: string): 'success' | 'warning' | 'danger' | 'info' {
  if (mode === 'allow') return 'success'
  if (mode === 'mask') return 'warning'
  if (mode === 'deny') return 'danger'
  return 'info'
}

function catalogLabel(resource: string, field: string): string {
  return catalog.value.find((item) => item.resource === resource && item.field === field)?.label ?? ''
}

function formatDate(value: string): string {
  if (!value) return '-'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

async function loadData() {
  loading.value = true
  try {
    const [catalogList, policyList, roleList, userPage, orgList] = await Promise.all([
      systemApi.fieldPolicies.catalog(),
      systemApi.fieldPolicies.list(),
      systemApi.roles.list(),
      systemApi.users.list({ page_size: 200 }),
      systemApi.orgs.list()
    ])
    catalog.value = catalogList
    policies.value = policyList
    roles.value = roleList
    users.value = userPage.items
    organizations.value = flattenOrganizations(orgList)
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '加载字段策略失败')
  } finally {
    loading.value = false
  }
}

function onSubjectTypeChange() {
  form.subjectId = ''
}

function onResourceChange() {
  const first = fieldOptions.value[0]
  form.field = first?.field ?? ''
}

function openCreate() {
  editingID.value = ''
  form.subjectType = 'role'
  form.subjectId = ''
  form.resource = resourceOptions.value[0] ?? ''
  form.field = fieldOptions.value[0]?.field ?? ''
  form.readMode = 'allow'
  form.writeAllowed = false
  dialogVisible.value = true
}

function openEdit(policy: FieldPolicy) {
  editingID.value = policy.id
  form.subjectType = policy.subject_type
  form.subjectId = policy.subject_id
  form.resource = policy.resource
  form.field = policy.field
  form.readMode = policy.read_mode
  form.writeAllowed = policy.write_allowed
  dialogVisible.value = true
}

async function submit() {
  if (!form.subjectId) {
    ElMessage.warning('请选择主体')
    return
  }
  if (!form.resource || !form.field) {
    ElMessage.warning('请选择资源与字段')
    return
  }
  saving.value = true
  try {
    await systemApi.fieldPolicies.upsert({
      subject_type: form.subjectType,
      subject_id: form.subjectId,
      resource: form.resource,
      field: form.field,
      read_mode: form.readMode,
      write_allowed: form.writeAllowed
    })
    ElMessage.success('字段策略已保存')
    dialogVisible.value = false
    await loadData()
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '保存字段策略失败')
  } finally {
    saving.value = false
  }
}

async function removePolicy(policy: FieldPolicy) {
  try {
    await ElMessageBox.confirm(
      `确认删除 ${subjectLabel(policy.subject_type)} ${policy.subject_name || policy.subject_code} 的字段策略 ${policy.resource}.${policy.field}？`,
      '删除字段策略',
      { type: 'warning' }
    )
  } catch {
    return
  }
  try {
    await systemApi.fieldPolicies.remove(policy.id)
    ElMessage.success('字段策略已删除')
    await loadData()
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '删除字段策略失败')
  }
}

onMounted(loadData)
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

.field-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.form-hint {
  margin-left: 12px;
  color: #64748b;
  font-size: 12px;
}
</style>
