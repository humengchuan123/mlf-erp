<template>
  <MasterDataCrud
    title="客商管理"
    description="维护客户、供应商及其联系信息。"
    permission="masterdata.partner"
    :api="api"
    :columns="columns"
    :fields="fields"
    :default-form="defaultForm"
    search-placeholder="搜索编码、名称、联系人或电话"
  />
</template>

<script setup lang="ts">
import { computed } from 'vue'
import MasterDataCrud from '@/components/MasterDataCrud.vue'
import type { ColumnConfig, CrudApi, FieldConfig } from '@/components/masterdata-types'
import { masterDataApi } from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'

const authStore = useAuthStore()
const api = masterDataApi.partners as unknown as CrudApi

const defaultForm = {
  code: '',
  name: '',
  type: 'both',
  category: '',
  contact: '',
  phone: '',
  email: '',
  address: '',
  tax_no: ''
}

const columns = computed<ColumnConfig[]>(() => {
  const items: ColumnConfig[] = [
    { key: 'code', label: '编码', width: 160 },
    { key: 'name', label: '名称', minWidth: 180 },
    {
      key: 'type',
      label: '类型',
      width: 120,
      formatter: (row) => {
        const labels: Record<string, string> = { customer: '客户', supplier: '供应商', both: '客户/供应商' }
        return labels[String(row.type)] ?? String(row.type)
      }
    },
    { key: 'contact', label: '联系人', width: 110 }
  ]
  if (authStore.canReadField('masterdata.partner', 'phone')) {
    items.push({ key: 'phone', label: '电话', width: 140 })
  }
  if (authStore.canReadField('masterdata.partner', 'email')) {
    items.push({ key: 'email', label: '邮箱', minWidth: 180 })
  }
  items.push({
    key: 'status',
    label: '状态',
    width: 90,
    formatter: (row) => (row.status === 'active' ? '启用' : '禁用')
  })
  return items
})

const fields = computed<FieldConfig[]>(() => {
  const items: FieldConfig[] = [
    { key: 'code', label: '编码', placeholder: '留空自动生成' },
    { key: 'name', label: '名称', required: true },
    {
      key: 'type',
      label: '类型',
      type: 'select',
      options: [
        { label: '客户', value: 'customer' },
        { label: '供应商', value: 'supplier' },
        { label: '客户/供应商', value: 'both' }
      ]
    },
    { key: 'category', label: '分类' },
    { key: 'contact', label: '联系人' }
  ]
  if (authStore.canReadField('masterdata.partner', 'phone')) {
    items.push({ key: 'phone', label: '电话' })
  }
  if (authStore.canReadField('masterdata.partner', 'email')) {
    items.push({ key: 'email', label: '邮箱' })
  }
  items.push({ key: 'address', label: '地址', type: 'textarea' })
  if (authStore.canReadField('masterdata.partner', 'tax_no')) {
    items.push({ key: 'tax_no', label: '税号' })
  }
  return items
})
</script>
