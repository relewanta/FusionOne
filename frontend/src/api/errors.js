import { decodeOrderError } from './contracts/order-v1.js'

/** A transport failure retaining its status and cause without coupling to UI. */
export class ApiError extends Error {
  constructor(message, { status, code, cause } = {}) {
    super(message, { cause })
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}
export function normalizeApiError(error) {
  if (error instanceof ApiError) return error
  const data = error?.response?.data
  let canonicalCode
  if (data && Object.hasOwn(data, 'error_code')) {
    try {
      canonicalCode = decodeOrderError(JSON.stringify(data)).error_code
    } catch {
      canonicalCode = 'invalid_error'
    }
  }
  const responseDetail = error?.response?.data
  const detail =
    typeof responseDetail === 'string'
      ? responseDetail.trim()
      : responseDetail?.error
  const machineDetail =
    typeof detail === 'string' && /^[a-z][a-z0-9]*(?:_[a-z0-9]+)+$/.test(detail)
  const salesMessages = {
    sales_configuration_unavailable:
      'Продажи нельзя включить. Не настроены выдача VPN или проверенные параметры оплаты.',
    sales_merchant_unverified:
      'Продажи нельзя включить. Проверьте настройки и подтверждённые ограничения платёжного провайдера.',
    inbound_separation_unverified:
      'Продажи нельзя включить. Проверка маршрутизации VPN отсутствует, устарела или обнаружила незавершённые операции.',
  }
  if (salesMessages[detail])
    return new ApiError(salesMessages[detail], {
      status: error?.response?.status,
      code: detail,
      cause: error,
    })
  if (detail === 'owner_required')
    return new ApiError(
      'Раздел доступен только владельцу. Войдите под аккаунтом владельца и обновите страницу.',
      {
        status: error?.response?.status,
        code: detail,
        cause: error,
      },
    )
  const knownMessage =
    detail === 'canonical_operations_unavailable'
      ? 'Состояние продаж пока недоступно: коммерческий профиль не подключён, продажи остаются закрытыми.'
      : detail === 'paid_tariff_requires_guarded_publication'
        ? 'Тариф не создан: сохраните его скрытым, затем используйте отдельную публикацию в каталоге.'
        : detail === 'active_tariff_terms_not_executable'
          ? 'Изменения не сохранены: новая цена или скидка не проходит проверку минимальной суммы или ограничений оплаты. Тариф и его текущая цена остались без изменений.'
          : detail === 'tariff_publication_validation_unavailable'
            ? 'Изменения не сохранены: не удалось проверить новые условия продажи. Повторите попытку позже.'
            : detail === 'tariff_revision_conflict'
              ? 'Тариф изменился после открытия редактора. Обновите сохранённую версию и повторите изменение.'
              : detail === 'tariff_squads_are_shared_product_policy'
                ? 'Группы серверов общие для продукта. Измените их в настройках продукта и откройте редактор тарифа заново.'
                : detail === 'tariff_not_found'
                  ? 'Тариф больше не существует. Обновите список тарифов.'
                  : detail === 'pause_tariff_before_delete'
                    ? 'Сначала приостановите продажи тарифа, затем повторите удаление.'
                    : detail === 'tariff_has_historical_orders'
                      ? 'Тариф уже использовался в заказах. Его нельзя удалить; оставьте его скрытым.'
                      : detail === 'verified_email_required'
                        ? 'Для оплаты привяжите и подтвердите email в Профиле.'
                        : detail === 'paid_offer_not_executable'
                          ? 'Публикация отклонена: проверьте срок, цену, число устройств и цену дополнительного устройства.'
                          : detail === 'panel_observation_unavailable'
                            ? 'Проверка не смогла подтвердить актуальное состояние Panel. Настройки Panel не менялись. Операция осталась открытой, автоматическая проверка продолжится.'
                            : detail === 'panel_state_conflict'
                              ? 'Panel отвечает, но её настройки отличаются от ожидаемых. Эта проверка ничего не меняла. Операция остаётся открытой; проверьте значения в списке и выберите дальнейшее действие.'
                              : null
  const message =
    knownMessage ||
    (machineDetail
      ? error?.response?.status === 403
        ? 'Действие недоступно. Проверьте права и текущее состояние.'
        : error?.response?.status === 409
          ? 'Данные изменились или действие недоступно в текущем состоянии. Обновите данные и проверьте условия.'
          : error?.response?.status === 400
            ? 'Проверьте введённые данные и обязательные условия.'
            : error?.response?.status === 429
              ? 'Слишком много запросов. Подождите немного и повторите.'
              : error?.response?.status >= 500 || !error?.response?.status
                ? 'Сервис временно недоступен. Повторите попытку позже.'
                : 'Не удалось выполнить действие. Проверьте его условия и повторите.'
      : typeof detail === 'string' && detail.trim()
        ? detail
        : error?.message || 'Произошла непредвиденная ошибка')
  return new ApiError(message, {
    status: error?.response?.status,
    code:
      canonicalCode ??
      (typeof error?.response?.data?.code === 'string'
        ? error.response.data.code
        : machineDetail
          ? detail
          : error?.code),
    cause: error,
  })
}
