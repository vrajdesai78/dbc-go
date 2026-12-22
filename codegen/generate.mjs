// From the repository root run npm ci --prefix codegen && node codegen/generate.mjs
import { readFileSync, writeFileSync } from 'node:fs'
import { createFromRoot } from 'codama'
import { rootNodeFromAnchor } from '@codama/nodes-from-anchor'
import { renderVisitor } from '@codama/renderers-go'

const idl = JSON.parse(readFileSync(new URL('./idl.json', import.meta.url)))
await createFromRoot(rootNodeFromAnchor(idl)).accept(renderVisitor('generated'))

// The Go renderer emits pointers for these nested Anchor options, but the
// Borsh encoder also needs a tag to write the one-byte presence marker.
for (const [file, field] of [
    ['type_config_parameters.go', 'TokenSupply'],
    ['type_pool_fee_parameters.go', 'DynamicFee'],
]) {
    const path = `generated/${file}`
    const source = readFileSync(path, 'utf8')
    const pattern = new RegExp(`^\\s*${field}\\s+\\*\\w+$`, 'm')
    if (!pattern.test(source)) throw new Error(`Review Codama option encoding for ${field}`)
    writeFileSync(path, source.replace(pattern, '$& `bin:"optional"`'))
}

// Rust embeds the fields of PoolConfig in ConfigWithTransferHook. Only the
// outer account carries a discriminator. Share the generated field codecs
// so the nested layout follows future IDL changes without duplicating fields.
function patchAccount(file, replacements) {
    const path = `generated/account_${file}.go`
    let source = readFileSync(path, 'utf8')
    for (const [before, after] of replacements) {
        if (source.split(before).length !== 2) throw new Error(`Review ${file} codec: ${before}`)
        source = source.replace(before, after)
    }
    writeFileSync(path, source)
}

patchAccount('pool_config', [
    ['if err := encoder.Encode(obj.QuoteMint)', `return obj.marshalFields(encoder)
}

func (obj *PoolConfig) marshalFields(encoder *ag_binary.Encoder) error {
	if err := encoder.Encode(obj.QuoteMint)`],
    ['if err := decoder.Decode(&obj.QuoteMint)', `return obj.unmarshalFields(decoder)
}

func (obj *PoolConfig) unmarshalFields(decoder *ag_binary.Decoder) error {
	if err := decoder.Decode(&obj.QuoteMint)`],
])
patchAccount('config_with_transfer_hook', [
    ['encoder.Encode(obj.Config)', 'obj.Config.marshalFields(encoder)'],
    ['decoder.Decode(&obj.Config)', 'obj.Config.unmarshalFields(decoder)'],
])
